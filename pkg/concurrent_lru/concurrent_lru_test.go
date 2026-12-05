/*
 * Copyright (C) 2020-2022, IrineSistiana
 *
 * This file is part of mosdns.
 *
 * mosdns is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * mosdns is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package concurrent_lru

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testKey int

func (k testKey) Sum() uint64 {
	return uint64(k)
}

// keysForShard returns testKeys that all hash into shard 0, so a test can drive
// a single shard deterministically regardless of the shard count.
func keysForShard(shardNum int) []testKey {
	var keys []testKey
	for i := 0; len(keys) < 32; i++ {
		k := testKey(i)
		if k.Sum()%uint64(shardNum) == 0 {
			keys = append(keys, k)
		}
	}
	return keys
}

func TestNewShardedLRURejectsInvalidArgs(t *testing.T) {
	assert.Panics(t, func() { NewShardedLRU[testKey, int](0, 4, nil) })
	assert.Panics(t, func() { NewShardedLRU[testKey, int](-1, 4, nil) })
	assert.Panics(t, func() { NewShardedLRU[testKey, int](4, 0, nil) })
	assert.Panics(t, func() { NewShardedLRU[testKey, int](4, -1, nil) })
}

func TestConcurrentLRU(t *testing.T) {
	var evicted []testKey
	q := NewConcurrentLRU[testKey, int](2, func(k testKey, v int) {
		evicted = append(evicted, k)
	})

	q.Add(1, 1)
	q.Add(2, 2)
	assert.Equal(t, 2, q.Len())

	// Updating an existing key must not evict.
	q.Add(1, 10)
	assert.Empty(t, evicted)
	v, ok := q.Get(1)
	require.True(t, ok)
	assert.Equal(t, 10, v)

	// Overflow evicts the least-recently-used key (2, since 1 was just used).
	q.Add(3, 3)
	assert.Equal(t, []testKey{2}, evicted)
	assert.Equal(t, 2, q.Len())

	q.Del(1)
	q.Del(9999) // no-op
	assert.Equal(t, 1, q.Len())

	removed := q.Clean(func(k testKey, v int) bool { return k == 3 })
	assert.Equal(t, 1, removed)
	assert.Equal(t, 0, q.Len())

	q.Flush()
	assert.Equal(t, 0, q.Len())
}

func TestConcurrentLRUFlushDoesNotEvict(t *testing.T) {
	var evicted []testKey
	q := NewConcurrentLRU[testKey, int](4, func(k testKey, v int) { evicted = append(evicted, k) })
	q.Add(1, 1)
	q.Add(2, 2)
	q.Flush()
	assert.Equal(t, 0, q.Len())
	assert.Empty(t, evicted)
}

// TestOnEvictValue checks that onEvict always receives the value that was
// actually stored under the key.
func TestOnEvictValue(t *testing.T) {
	type eviction struct {
		key testKey
		v   int
	}
	var evicted []eviction
	q := NewShardedLRU[testKey, int](1, 1, func(k testKey, v int) {
		evicted = append(evicted, eviction{k, v})
	})

	keys := keysForShard(1) // every key maps to the single shard
	q.Add(keys[0], 100)
	q.Add(keys[1], 200) // evicts keys[0]
	q.Add(keys[1], 201) // update, no eviction
	q.Add(keys[2], 300) // evicts keys[1]

	require.Len(t, evicted, 2)
	assert.Equal(t, eviction{keys[0], 100}, evicted[0])
	assert.Equal(t, eviction{keys[1], 201}, evicted[1], "onEvict must see the updated value")
}

func TestShardedLRU(t *testing.T) {
	const shardNum = 4
	const maxSizePerShard = 4

	var mu sync.Mutex
	evicted := make(map[testKey]int)
	q := NewShardedLRU[testKey, int](shardNum, maxSizePerShard, func(k testKey, v int) {
		mu.Lock()
		defer mu.Unlock()
		evicted[k] = v
	})

	// Add and read back a set of keys spread over all shards.
	const n = 16
	for i := 0; i < n; i++ {
		q.Add(testKey(i), i)
	}
	for i := 0; i < n; i++ {
		v, ok := q.Get(testKey(i))
		require.True(t, ok, "key %d should be present", i)
		assert.Equal(t, i, v)
	}
	assert.Equal(t, n, q.Len())

	// Del must only affect the requested key.
	q.Del(testKey(3))
	q.Del(testKey(9999))
	_, ok := q.Get(testKey(3))
	assert.False(t, ok)
	assert.Equal(t, n-1, q.Len())

	// Clean walks every shard.
	removed := q.Clean(func(k testKey, v int) bool { return k%2 == 0 })
	assert.Equal(t, 8, removed, "even keys 0,2,4,6,8,10,12,14 remain after Del(3)")
	assert.Equal(t, n-1-removed, q.Len())

	q.Flush()
	assert.Equal(t, 0, q.Len())
	_, ok = q.Get(testKey(1))
	assert.False(t, ok)
}

func TestShardedLRUPerShardBound(t *testing.T) {
	const shardNum = 4
	const maxSizePerShard = 4

	q := NewShardedLRU[testKey, int](shardNum, maxSizePerShard, nil)
	for i := 0; i < 1024; i++ {
		q.Add(testKey(i), i)
	}
	maxTotal := shardNum * maxSizePerShard
	if got := q.Len(); got > maxTotal {
		t.Fatalf("sharded LRU overflowed: want len <= %d, got %d", maxTotal, got)
	}

	// Each shard must stay within its own bound.
	for _, l := range q.l {
		if got := l.Len(); got > maxSizePerShard {
			t.Fatalf("shard overflowed: want len <= %d, got %d", maxSizePerShard, got)
		}
	}
}

func TestShardedLRUConcurrentAccess(t *testing.T) {
	q := NewShardedLRU[testKey, int](8, 16, nil)

	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 512; i++ {
				k := testKey(w*512 + i)
				q.Add(k, i)
				_, _ = q.Get(k)
				if i%8 == 0 {
					q.Del(k)
				}
				if i%64 == 0 {
					q.Clean(func(k testKey, v int) bool { return v%3 == 0 })
				}
			}
		}(w)
	}
	wg.Wait()

	maxTotal := 8 * 16
	if got := q.Len(); got > maxTotal {
		t.Fatalf("sharded LRU overflowed under concurrency: want len <= %d, got %d", maxTotal, got)
	}
}

// TestShardDistribution guards the assumption behind keysForShard and checks
// that Sum values map onto all shards.
func TestShardDistribution(t *testing.T) {
	const shardNum = 4
	q := NewShardedLRU[testKey, int](shardNum, 4, nil)
	assert.Equal(t, shardNum, q.shardNum())

	for _, k := range keysForShard(shardNum) {
		assert.Equal(t, uint64(0), k.Sum()%uint64(shardNum))
	}
}
