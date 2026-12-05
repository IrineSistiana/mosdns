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

// Package concurrent_map implements a map that is safe for concurrent use,
// split into a fixed number of independently locked shards.
package concurrent_map

import (
	"sync"
)

// MapShardSize is the number of shards in a Map.
const (
	MapShardSize = 64
)

// Hashable is a key that can be mapped to a shard.
type Hashable interface {
	comparable
	Sum() uint64
}

// TestAndSetFunc is the callback used by TestAndSet. It is invoked while the
// shard lock is held, so it must not call back into the same Map.
type TestAndSetFunc[K comparable, V any] func(key K, v V, ok bool) (newV V, setV, deleteV bool)

// Map is a sharded map. It is safe for concurrent use.
type Map[K Hashable, V any] struct {
	shards [MapShardSize]shard[K, V]
}

// NewMap returns an unbounded Map.
func NewMap[K Hashable, V any]() *Map[K, V] {
	m := new(Map[K, V])
	for i := range m.shards {
		m.shards[i] = newShard[K, V](0)
	}
	return m
}

// NewMapCache returns a Map whose total size is bounded to approximately size
// entries. Because the bound is applied per shard, the actual maximum size is
// MapShardSize*max(1, size/MapShardSize), so it may be slightly smaller than
// size, and every shard holds at least one entry. If size <= 0, it is
// equivalent to NewMap().
func NewMapCache[K Hashable, V any](size int) *Map[K, V] {
	sizePerShard := 0
	if size > 0 {
		sizePerShard = max(1, size/MapShardSize)
	}
	m := new(Map[K, V])
	for i := range m.shards {
		m.shards[i] = newShard[K, V](sizePerShard)
	}
	return m
}

func (m *Map[K, V]) getShard(key K) *shard[K, V] {
	return &m.shards[key.Sum()%MapShardSize]
}

// Get returns the value stored for key.
func (m *Map[K, V]) Get(key K) (V, bool) {
	return m.getShard(key).get(key)
}

// Set stores v under key. If the shard is at its size limit, an arbitrary
// entry is evicted to make room.
func (m *Map[K, V]) Set(key K, v V) {
	m.getShard(key).set(key, v)
}

// Del removes key. It is a no-op if key is not present.
func (m *Map[K, V]) Del(key K) {
	m.getShard(key).del(key)
}

// TestAndSet atomically inspects the value stored for key and applies the
// result of f. See TestAndSetFunc for the callback contract.
func (m *Map[K, V]) TestAndSet(key K, f func(v V, ok bool) (newV V, setV, delV bool)) {
	m.getShard(key).testAndSet(key, f)
}

// RangeDo calls f for every entry. If f returns an error, iteration stops and
// the same error is returned by RangeDo.
//
// f is called while the shard lock is held, so it must not call back into the
// same Map. Returning setV stores newV under k; returning delV removes k.
func (m *Map[K, V]) RangeDo(f func(k K, v V) (newV V, setV, delV bool, err error)) error {
	for i := range m.shards {
		if err := m.shards[i].rangeDo(f); err != nil {
			return err
		}
	}
	return nil
}

// Len returns the total number of entries across all shards.
func (m *Map[K, V]) Len() int {
	l := 0
	for i := range m.shards {
		l += m.shards[i].len()
	}
	return l
}

// Flush removes all entries.
func (m *Map[K, V]) Flush() {
	for i := range m.shards {
		m.shards[i].flush()
	}
}

// shard is a single map protected by a RWMutex.
type shard[K comparable, V any] struct {
	l   sync.RWMutex
	max int // Negative or zero max means no limit.
	m   map[K]V
}

func newShard[K comparable, V any](max int) shard[K, V] {
	return shard[K, V]{
		max: max,
		m:   make(map[K]V),
	}
}

func (m *shard[K, V]) get(key K) (V, bool) {
	m.l.RLock()
	defer m.l.RUnlock()
	v, ok := m.m[key]
	return v, ok
}

func (m *shard[K, V]) set(key K, v V) {
	m.l.Lock()
	defer m.l.Unlock()
	// Only evict when inserting a new key would exceed the limit. Overwriting
	// an existing key must not drop unrelated entries.
	if _, exists := m.m[key]; !exists && m.max > 0 && len(m.m) >= m.max {
		for k := range m.m {
			delete(m.m, k)
			break
		}
	}
	m.m[key] = v
}

func (m *shard[K, V]) del(key K) {
	m.l.Lock()
	defer m.l.Unlock()
	delete(m.m, key)
}

func (m *shard[K, V]) testAndSet(key K, f func(v V, ok bool) (newV V, setV, delV bool)) {
	m.l.Lock()
	defer m.l.Unlock()
	v, ok := m.m[key]
	newV, setV, deleteV := f(v, ok)
	switch {
	case setV:
		m.m[key] = newV
	case deleteV && ok:
		delete(m.m, key)
	}
}

func (m *shard[K, V]) len() int {
	m.l.RLock()
	defer m.l.RUnlock()
	return len(m.m)
}

func (m *shard[K, V]) flush() {
	m.l.Lock()
	defer m.l.Unlock()
	m.m = make(map[K]V)
}

// rangeDo iterates the shard while holding its write lock so that f may modify
// entries. The lock is released when f returns an error.
func (m *shard[K, V]) rangeDo(f func(k K, v V) (newV V, setV, delV bool, err error)) error {
	m.l.Lock()
	defer m.l.Unlock()
	for k, v := range m.m {
		newV, setV, deleteV, err := f(k, v)
		if err != nil {
			return err
		}
		switch {
		case setV:
			m.m[k] = newV
		case deleteV:
			delete(m.m, k)
		}
	}
	return nil
}
