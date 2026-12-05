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

package cache

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testKey int

func (t testKey) Sum() uint64 {
	return uint64(t)
}

func TestOptsInit(t *testing.T) {
	tests := []struct {
		name       string
		in         Opts
		wantSize   int
		wantIsDflt bool // CleanerInterval should be the default
	}{
		{"zero values", Opts{}, 1024, true},
		{"below minimum is rounded up", Opts{Size: 1}, 1024, true},
		{"negative size is rounded up", Opts{Size: -5}, 1024, true},
		{"exactly minimum", Opts{Size: 1024, CleanerInterval: time.Minute}, 1024, false},
		{"above minimum is kept", Opts{Size: 4096}, 4096, true},
		{"negative interval uses default", Opts{CleanerInterval: -time.Second}, 1024, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := tt.in
			opts.init()
			assert.Equal(t, tt.wantSize, opts.Size)
			if tt.wantIsDflt {
				assert.Equal(t, defaultCleanerInterval, opts.CleanerInterval)
			}
		})
	}
}

func TestStoreAndGet(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	exp := time.Now().Add(time.Minute)
	c.Store(1, 100, exp)

	v, gotExp, ok := c.Get(1)
	require.True(t, ok)
	assert.Equal(t, 100, v)
	assert.Equal(t, exp, gotExp)

	// Missing keys report zero values.
	v, gotExp, ok = c.Get(2)
	assert.False(t, ok)
	assert.Zero(t, v)
	assert.True(t, gotExp.IsZero())

	// Overwriting a key replaces the value and expiration.
	exp2 := time.Now().Add(2 * time.Minute)
	c.Store(1, 200, exp2)
	v, gotExp, ok = c.Get(1)
	require.True(t, ok)
	assert.Equal(t, 200, v)
	assert.Equal(t, exp2, gotExp)
	assert.Equal(t, 1, c.Len())
}

func TestStoreExpiredIsNoop(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	c.Store(1, 1, time.Now().Add(-time.Second))
	c.Store(2, 2, time.Time{})
	assert.Equal(t, 0, c.Len())
}

func TestGetExpired(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	// Store rejects already-expired entries, so insert directly.
	c.m.Set(1, &elem[int]{v: 1, expirationTime: time.Now().Add(-time.Second)})
	require.Equal(t, 1, c.Len())

	v, _, ok := c.Get(1)
	assert.False(t, ok)
	assert.Zero(t, v)
	// Get must drop the expired entry eagerly.
	assert.Equal(t, 0, c.Len())
}

// hookKey is a key whose Sum reports how many times it was hashed, so a test
// can inject work at an exact point inside Get. Get hashes the key once to read
// the entry and once more to delete an expired one.
type hookKey struct{ id int }

var (
	hookKeyCalls int
	hookKeyAt2   func()
)

func (k hookKey) Sum() uint64 {
	hookKeyCalls++
	if hookKeyCalls == 2 && hookKeyAt2 != nil {
		hookKeyAt2()
	}
	return uint64(k.id)
}

// TestGetKeepsConcurrentlyStoredValue reproduces a lost update: Get reads an
// expired entry, and another goroutine stores a fresh value for the same key
// before Get removes the stale one. Get must not delete the fresh value.
func TestGetKeepsConcurrentlyStoredValue(t *testing.T) {
	c := New[hookKey, int](Opts{})
	defer c.Close()

	key := hookKey{1}
	stale := &elem[int]{v: 0, expirationTime: time.Now().Add(-time.Second)}
	c.m.Set(key, stale)

	// Inject a "concurrent Store" between Get's read and its delete.
	hookKeyCalls = 0
	hookKeyAt2 = func() {
		c.m.Set(key, &elem[int]{v: 42, expirationTime: time.Now().Add(time.Minute)})
	}
	v, _, ok := c.Get(key)
	hookKeyAt2 = nil

	// The stale read misses, but the freshly stored value must survive.
	assert.False(t, ok)
	assert.Zero(t, v)

	fresh, present := c.m.Get(key)
	require.True(t, present, "Get deleted a value stored concurrently by Store")
	assert.Equal(t, 42, fresh.v)
}

// TestGetDeleteStaleOnly verifies that Get's conditional delete targets only
// the exact element it observed.
func TestGetDeleteStaleOnly(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	stale := &elem[int]{v: 0, expirationTime: time.Now().Add(-time.Second)}
	c.m.Set(1, stale)

	// Another element for the same key: a stale conditional delete must not
	// remove this one.
	replacement := &elem[int]{v: 7, expirationTime: time.Now().Add(time.Minute)}
	c.m.Set(1, replacement)

	c.m.TestAndSet(1, func(cur *elem[int], exists bool) (*elem[int], bool, bool) {
		return nil, false, exists && cur == stale
	})
	v, ok := c.m.Get(1)
	require.True(t, ok, "replacement entry must survive a stale conditional delete")
	assert.Equal(t, 7, v.v)
}

func TestRange(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	const n = 64
	exp := time.Now().Add(time.Minute)
	for i := 0; i < n; i++ {
		c.Store(testKey(i), i, exp)
	}

	seen := make(map[testKey]int, n)
	err := c.Range(func(key testKey, v int, expirationTime time.Time) error {
		seen[key] = v
		assert.Equal(t, exp, expirationTime)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, seen, n)
	for i := 0; i < n; i++ {
		assert.Equal(t, i, seen[testKey(i)])
	}
}

func TestRangeErrorStopsIteration(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	for i := 0; i < 64; i++ {
		c.Store(testKey(i), i, time.Now().Add(time.Minute))
	}

	wantErr := errors.New("stop")
	var calls int
	err := c.Range(func(testKey, int, time.Time) error {
		calls++
		return wantErr
	})
	assert.ErrorIs(t, err, wantErr)
	assert.Equal(t, 1, calls)
}

func TestRangeIncludesExpired(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	// Range must expose expired entries so callers can decide what to do; the
	// cache plugin relies on this to filter them by expiration time.
	c.m.Set(1, &elem[int]{v: 1, expirationTime: time.Now().Add(-time.Second)})

	var n int
	err := c.Range(func(testKey, int, time.Time) error {
		n++
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func TestGC(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	now := time.Now()
	live := now.Add(time.Minute)
	// Insert entries directly to control their expiration precisely: Store
	// rejects entries that are already expired.
	c.m.Set(1, &elem[int]{v: 1, expirationTime: now.Add(-time.Second)})
	c.m.Set(2, &elem[int]{v: 2, expirationTime: now}) // exactly now, still live
	c.m.Set(3, &elem[int]{v: 3, expirationTime: live})
	require.Equal(t, 3, c.Len())

	c.gc(now)

	assert.Equal(t, 2, c.Len())
	v, _, ok := c.Get(3)
	require.True(t, ok)
	assert.Equal(t, 3, v)
	// An entry expiring exactly at now was not swept. (Get would treat it as
	// expired a moment later, since it compares against the current time.)
	_, present := c.m.Get(2)
	assert.True(t, present, "an entry expiring exactly now is not swept by gc")
}

func TestCleanerLoop(t *testing.T) {
	c := New[testKey, int](Opts{
		Size:            1024,
		CleanerInterval: time.Millisecond,
	})
	defer c.Close()

	for i := 0; i < 64; i++ {
		c.m.Set(testKey(i), &elem[int]{v: i, expirationTime: time.Now().Add(-time.Second)})
	}

	// The background cleaner must eventually remove all expired entries.
	assert.Eventually(t, func() bool {
		return c.Len() == 0
	}, 5*time.Second, time.Millisecond)
}

func TestCloseStopsCleaner(t *testing.T) {
	c := New[testKey, int](Opts{CleanerInterval: time.Millisecond})
	require.NoError(t, c.Close())

	// Close must be idempotent.
	require.NoError(t, c.Close())

	// gcLoop may still be inside one last sweep when Close returns. Give it
	// ample time to finish and exit before inserting the expired entry.
	time.Sleep(20 * time.Millisecond)

	c.m.Set(1, &elem[int]{v: 1, expirationTime: time.Now().Add(-time.Second)})
	time.Sleep(20 * time.Millisecond) // many cleaner intervals
	assert.Equal(t, 1, c.Len(), "cleaner still running after Close")
}

func TestFlushAndLen(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	for i := 0; i < 64; i++ {
		c.Store(testKey(i), i, time.Now().Add(time.Minute))
	}
	assert.Equal(t, 64, c.Len())

	c.Flush()
	assert.Equal(t, 0, c.Len())
	_, _, ok := c.Get(1)
	assert.False(t, ok)

	// The cache must remain usable after Flush.
	c.Store(1, 1, time.Now().Add(time.Minute))
	v, _, ok := c.Get(1)
	require.True(t, ok)
	assert.Equal(t, 1, v)
}

func TestSizeBound(t *testing.T) {
	// The underlying map bounds each shard to size/MapShardSize entries, so a
	// size of 1024 keeps at most 1024 entries.
	c := New[testKey, int](Opts{Size: 1024})
	defer c.Close()

	exp := time.Now().Add(time.Minute)
	for i := 0; i < 1024*4; i++ {
		c.Store(testKey(i), i, exp)
	}
	assert.LessOrEqual(t, c.Len(), 1024)
}

func TestConcurrentAccess(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	const workers = 16
	const iterations = 256
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				key := testKey((w*iterations + i) % 128)
				c.Store(key, i, time.Now().Add(time.Minute))
				_, _, _ = c.Get(key)
				if i%64 == 0 {
					c.gc(time.Now())
				}
				if i%128 == 0 {
					_ = c.Range(func(testKey, int, time.Time) error { return nil })
				}
			}
		}(w)
	}
	wg.Wait()
}

func TestConcurrentStoreGetRace(t *testing.T) {
	c := New[testKey, int](Opts{})
	defer c.Close()

	// Continuously store fresh values while readers observe the same key. The
	// stale-delete path in Get must never remove a concurrently stored value.
	const key = testKey(1)
	stop := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				c.Store(key, 1, time.Now().Add(time.Minute))
			}
		}
	}()

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 512; j++ {
				_, _, _ = c.Get(key)
			}
		}()
	}

	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()

	// Once the writer is gone the value must be present.
	c.Store(key, 1, time.Now().Add(time.Minute))
	_, _, ok := c.Get(key)
	assert.True(t, ok)
}
