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

package lru

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checkConsistent verifies that the index map and the list agree.
func checkConsistent(t *testing.T, q *LRU[int, int]) {
	t.Helper()
	assert.Equal(t, len(q.m), q.l.Len(), "index map and list length diverged")
	assert.Equal(t, len(q.m), q.Len())

	// Every list element must be indexed, and be the index target.
	n := 0
	for e := q.l.Front(); e != nil; e = e.Next() {
		n++
		require.Same(t, e, q.m[e.Value.key], "element %d is not indexed", e.Value.key)
	}
	assert.Equal(t, len(q.m), n)
}

// order returns the keys from least to most recently used.
func order(q *LRU[int, int]) []int {
	s := make([]int, 0, q.Len())
	for e := q.l.Front(); e != nil; e = e.Next() {
		s = append(s, e.Value.key)
	}
	return s
}

func TestNewLRURejectsNonPositiveSize(t *testing.T) {
	assert.Panics(t, func() { NewLRU[int, int](0, nil) })
	assert.Panics(t, func() { NewLRU[int, int](-1, nil) })
}

func TestAddAndGet(t *testing.T) {
	q := NewLRU[int, int](4, nil)

	// Duplicate adds update in place and must not grow the LRU.
	for i := 0; i < 5; i++ {
		q.Add(1, 100+i)
	}
	assert.Equal(t, 1, q.Len())
	v, ok := q.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 104, v)
	checkConsistent(t, q)

	// Missing keys are reported as absent.
	_, ok = q.Get(2)
	assert.False(t, ok)

	q.Add(2, 2)
	q.Add(3, 3)
	assert.Equal(t, []int{1, 2, 3}, order(q))
	checkConsistent(t, q)
}

func TestOverflowEvictsOldest(t *testing.T) {
	var evicted []int
	q := NewLRU[int, int](2, func(k, v int) {
		assert.Equal(t, k, v, "onEvict should report the stored value")
		evicted = append(evicted, k)
	})

	q.Add(1, 1)
	q.Add(2, 2)
	q.Add(3, 3)

	assert.Equal(t, []int{1}, evicted)
	assert.Equal(t, 2, q.Len())
	assert.Equal(t, []int{2, 3}, order(q))
	_, ok := q.Get(1)
	assert.False(t, ok)
	checkConsistent(t, q)

	// A Get refreshes recency: after Get(2) the order is 3, 2, so adding 4
	// must evict key 3 rather than key 2.
	_, ok = q.Get(2)
	require.True(t, ok)
	q.Add(4, 4)
	assert.Equal(t, []int{1, 3}, evicted)
	assert.Equal(t, []int{2, 4}, order(q))
	checkConsistent(t, q)
}

func TestAddDoesNotEvictWhenUpdating(t *testing.T) {
	var evicted []int
	q := NewLRU[int, int](2, func(k, v int) { evicted = append(evicted, k) })
	q.Add(1, 1)
	q.Add(2, 2)

	// Updating an existing key at full capacity must not evict anything.
	q.Add(1, 10)
	assert.Empty(t, evicted)
	assert.Equal(t, []int{2, 1}, order(q))
	checkConsistent(t, q)
}

func TestDel(t *testing.T) {
	var evicted []int
	q := NewLRU[int, int](3, func(k, v int) { evicted = append(evicted, k) })
	q.Add(1, 1)
	q.Add(2, 2)
	q.Add(3, 3)

	q.Del(2)
	q.Del(9999) // no-op
	assert.Equal(t, []int{2}, evicted)
	assert.Equal(t, []int{1, 3}, order(q))
	checkConsistent(t, q)
}

func TestPopOldest(t *testing.T) {
	var evicted []int
	q := NewLRU[int, int](3, func(k, v int) { evicted = append(evicted, k) })
	q.Add(1, 1)
	q.Add(2, 2)
	q.Add(3, 3)

	for _, want := range []int{1, 2, 3} {
		key, v, ok := q.PopOldest()
		require.True(t, ok)
		assert.Equal(t, want, key)
		assert.Equal(t, want, v)
		checkConsistent(t, q)
	}

	key, v, ok := q.PopOldest()
	assert.False(t, ok)
	assert.Zero(t, key)
	assert.Zero(t, v)

	// PopOldest hands ownership to the caller, so onEvict must not fire.
	assert.Empty(t, evicted)
}

func TestClean(t *testing.T) {
	var evicted []int
	q := NewLRU[int, int](8, func(k, v int) { evicted = append(evicted, k) })
	for i := 1; i <= 5; i++ {
		q.Add(i, i)
	}

	// Refresh 2 and 4 so their position differs from insertion order.
	_, _ = q.Get(2)
	_, _ = q.Get(4)
	assert.Equal(t, []int{1, 3, 5, 2, 4}, order(q))

	removed := q.Clean(func(k, v int) bool { return k%2 == 0 })
	assert.Equal(t, 2, removed)
	assert.ElementsMatch(t, []int{2, 4}, evicted)
	assert.Equal(t, []int{1, 3, 5}, order(q))
	checkConsistent(t, q)

	// Cleaning an empty LRU is a no-op.
	q.Flush()
	assert.Equal(t, 0, q.Clean(func(int, int) bool { return true }))
}

func TestFlush(t *testing.T) {
	var evicted []int
	q := NewLRU[int, int](4, func(k, v int) { evicted = append(evicted, k) })
	q.Add(1, 1)
	q.Add(2, 2)

	q.Flush()
	assert.Equal(t, 0, q.Len())
	assert.Nil(t, q.l.Front())
	assert.Empty(t, evicted, "Flush must not call onEvict")
	checkConsistent(t, q)

	// The LRU must stay usable after Flush.
	q.Add(3, 3)
	v, ok := q.Get(3)
	assert.True(t, ok)
	assert.Equal(t, 3, v)
	checkConsistent(t, q)
}

func TestNilOnEvict(t *testing.T) {
	q := NewLRU[int, int](1, nil)
	q.Add(1, 1)
	q.Add(2, 2) // overflow eviction
	q.Del(2)
	q.Flush()
	assert.Equal(t, 0, q.Len())
}
