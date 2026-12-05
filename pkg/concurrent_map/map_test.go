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

package concurrent_map

import (
	"errors"
	"sync"
	"testing"
)

type testMapHashable uint64

func (h testMapHashable) Sum() uint64 {
	return uint64(h)
}

func Test_Map(t *testing.T) {
	m := NewMap[testMapHashable, int]()
	wg := sync.WaitGroup{}

	// test add
	for i := 0; i < 512; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.Set(testMapHashable(i), i)
		}()
	}
	wg.Wait()

	// test range
	wantErr := errors.New("")
	f := func(key testMapHashable, v int) (newV int, setV bool, deleteV bool, err error) {
		return 0, false, false, wantErr
	}
	if wantErr != m.RangeDo(f) {
		t.Fatal("range should return a error")
	}

	cc := make([]bool, 512)
	f = func(key testMapHashable, v int) (newV int, setV bool, deleteV bool, err error) {
		cc[key] = true
		return 0, false, false, nil
	}
	_ = m.RangeDo(f)
	for _, ok := range cc {
		if !ok {
			t.Fatal("test or range failed")
		}
	}

	// test get
	for i := 0; i < 512; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, ok := m.Get(testMapHashable(i))
			if !ok {
				t.Error()
				return
			}
			if v != i {
				t.Error()
				return
			}
		}()
	}
	wg.Wait()

	// test len
	if m.Len() != 512 {
		t.Fatal()
	}

	// test del
	for i := 0; i < 512; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.Del(testMapHashable(i))
		}()
	}
	wg.Wait()
	if m.Len() != 0 {
		t.Fatal()
	}
}

func TestConcurrentMap_TestAndSet(t *testing.T) {
	cm := NewMap[testMapHashable, int]()
	wg := sync.WaitGroup{}

	f := func(v int, ok bool) (newV int, setV bool, deleteV bool) {
		return 1, true, false
	}

	for i := 0; i < 512; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cm.TestAndSet(1, f)
		}()
	}
	wg.Wait()

	v, _ := cm.Get(1)
	if v != 1 {
		t.Fatal()
	}

	// test delete
	f = func(v int, ok bool) (newV int, setV bool, deleteV bool) {
		return 1, false, true
	}
	cm.TestAndSet(1, f)
	_, ok := cm.Get(1)
	if ok {
		t.Fatal()
	}
}

func TestMapCacheSizeBound(t *testing.T) {
	t.Run("small size still bounded", func(t *testing.T) {
		// Sizes below MapShardSize used to round the per-shard limit down to
		// zero, which made the map unbounded. They must be clamped to one entry
		// per shard instead.
		m := NewMapCache[testMapHashable, int](1)
		for i := 0; i < 1024; i++ {
			m.Set(testMapHashable(i), i)
		}
		if got, want := m.Len(), MapShardSize; got > want {
			t.Fatalf("map exceeded the per-shard bound: got len %d, want <= %d", got, want)
		}
	})

	t.Run("zero and negative sizes are unbounded", func(t *testing.T) {
		for _, size := range []int{0, -1} {
			m := NewMapCache[testMapHashable, int](size)
			for i := 0; i < 512; i++ {
				m.Set(testMapHashable(i), i)
			}
			if got := m.Len(); got != 512 {
				t.Fatalf("size %d: want all 512 entries kept, got %d", size, got)
			}
		}
	})
}

func TestShardSetKeepsExistingKeys(t *testing.T) {
	// A shard of max 2 must not drop a live entry when overwriting an existing
	// key, and must only hold two entries.
	s := newShard[testMapHashable, int](2)
	s.set(1, 1)
	s.set(2, 2)
	if got := s.len(); got != 2 {
		t.Fatalf("want 2 entries, got %d", got)
	}

	s.set(1, 100) // overwrite: must not evict anything
	if got := s.len(); got != 2 {
		t.Fatalf("overwrite evicted an entry: want 2 entries, got %d", got)
	}
	if v, ok := s.get(1); !ok || v != 100 {
		t.Fatalf("want (100, true), got (%d, %v)", v, ok)
	}
	if v, ok := s.get(2); !ok || v != 2 {
		t.Fatalf("key 2 was evicted by an overwrite of key 1: got (%d, %v)", v, ok)
	}

	// Inserting a third key must evict exactly one entry.
	s.set(3, 3)
	if got := s.len(); got != 2 {
		t.Fatalf("want 2 entries after overflow, got %d", got)
	}
	if v, ok := s.get(3); !ok || v != 3 {
		t.Fatalf("newly inserted key missing: got (%d, %v)", v, ok)
	}
}

func TestFlush(t *testing.T) {
	m := NewMap[testMapHashable, int]()
	for i := 0; i < 512; i++ {
		m.Set(testMapHashable(i), i)
	}
	m.Flush()
	if got := m.Len(); got != 0 {
		t.Fatalf("Flush left %d entries", got)
	}

	// The map must remain usable after Flush.
	m.Set(testMapHashable(1), 1)
	if v, ok := m.Get(testMapHashable(1)); !ok || v != 1 {
		t.Fatalf("map unusable after Flush: got (%d, %v)", v, ok)
	}
}

// TestFlushRace guards against flushing the map while other goroutines read and
// write it. Run with -race.
func TestFlushRace(t *testing.T) {
	m := NewMap[testMapHashable, int]()
	for i := 0; i < 512; i++ {
		m.Set(testMapHashable(i), i)
	}

	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 256; i++ {
				k := testMapHashable(w*256 + i)
				m.Set(k, i)
				_, _ = m.Get(k)
				_ = m.Len()
			}
		}(w)
	}
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 64; i++ {
				m.Flush()
			}
		}()
	}
	wg.Wait()
}

func TestRangeDoMutates(t *testing.T) {
	m := NewMap[testMapHashable, int]()
	m.Set(1, 1)
	m.Set(2, 2)
	m.Set(3, 3)

	// setV replaces the value, delV removes the key.
	err := m.RangeDo(func(k testMapHashable, v int) (int, bool, bool, error) {
		switch v {
		case 1:
			return 10, true, false, nil
		case 2:
			return 0, false, true, nil
		}
		return 0, false, false, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if v, ok := m.Get(1); !ok || v != 10 {
		t.Fatalf("setV not applied: got (%d, %v)", v, ok)
	}
	if _, ok := m.Get(2); ok {
		t.Fatal("delV not applied")
	}
	if v, ok := m.Get(3); !ok || v != 3 {
		t.Fatalf("untouched key changed: got (%d, %v)", v, ok)
	}
}

func BenchmarkConcurrentMap_Get_And_Set(b *testing.B) {
	keys := make([]testMapHashable, 2048)
	m := NewMap[testMapHashable, int]()
	for i := 0; i < 2048; i++ {
		key := testMapHashable(i)
		keys[i] = key
		m.Set(key, i)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			i++
			key := keys[i%2048]
			m.Set(key, i)
			m.Get(key)
		}
	})
}

func Benchmark_RWMutexMap_Get_And_Set(b *testing.B) {
	keys := make([]int, 2048)
	rwm := new(sync.RWMutex)
	m := make(map[int]int, 2048)
	for i := 0; i < 2048; i++ {
		keys[i] = i
		m[i] = i
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			i++
			key := keys[i%2048]

			rwm.Lock()
			m[key] = i
			rwm.Unlock()

			rwm.RLock()
			_ = m[key]
			rwm.RUnlock()
		}
	})
}
