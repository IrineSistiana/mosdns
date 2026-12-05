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

// Package lru implements a size-bounded, least-recently-used map.
//
// A lookup counts as a use: Get moves the entry to the most-recently-used
// position. Adding a new key while the LRU is full evicts the least-recently
// used entry first.
//
// An LRU is not safe for concurrent use. See pkg/concurrent_lru for a
// lock-protected variant.
package lru

import (
	"fmt"

	"github.com/IrineSistiana/mosdns/v5/pkg/list"
)

// LRU is a map bounded to maxSize entries that evicts the least-recently-used
// entry when a new key is added while the LRU is full.
type LRU[K comparable, V any] struct {
	maxSize int
	onEvict func(key K, v V)

	l *list.List[KV[K, V]]
	m map[K]*list.Elem[KV[K, V]]
}

// KV is the key-value pair stored in a list element.
type KV[K comparable, V any] struct {
	key K
	v   V
}

// NewLRU returns an empty LRU that holds at most maxSize entries.
//
// If onEvict is not nil, it is called for every entry that leaves the LRU as a
// result of Add (including replacement of an existing key), Del, Clean, or an
// overflow eviction. It is not called by PopOldest or Flush, whose caller takes
// over ownership of the removed entries.
//
// NewLRU panics if maxSize is not positive.
func NewLRU[K comparable, V any](maxSize int, onEvict func(key K, v V)) *LRU[K, V] {
	if maxSize <= 0 {
		panic(fmt.Sprintf("lru: invalid max size: %d", maxSize))
	}

	return &LRU[K, V]{
		maxSize: maxSize,
		onEvict: onEvict,
		l:       list.New[KV[K, V]](),
		m:       make(map[K]*list.Elem[KV[K, V]]),
	}
}

// Add inserts or updates key and marks it as the most recently used entry.
// If the LRU is full, the least-recently-used entry is evicted first.
func (q *LRU[K, V]) Add(key K, v V) {
	if e, ok := q.m[key]; ok { // update existed key
		e.Value.v = v
		q.l.PushBack(q.l.PopElem(e))
		return
	}

	for q.Len() >= q.maxSize {
		oldKey, oldV, _ := q.PopOldest()
		if q.onEvict != nil {
			q.onEvict(oldKey, oldV)
		}
	}

	e := list.NewElem(KV[K, V]{
		key: key,
		v:   v,
	})
	q.m[key] = e
	q.l.PushBack(e)
}

// Del removes key from the LRU. It is a no-op if key is not present.
// onEvict is called if the entry existed.
func (q *LRU[K, V]) Del(key K) {
	if e := q.m[key]; e != nil {
		q.delElem(e)
	}
}

func (q *LRU[K, V]) delElem(e *list.Elem[KV[K, V]]) {
	key, v := e.Value.key, e.Value.v
	q.l.PopElem(e)
	delete(q.m, key)
	if q.onEvict != nil {
		q.onEvict(key, v)
	}
}

// PopOldest removes and returns the least-recently-used entry. ok is false if
// the LRU is empty.
func (q *LRU[K, V]) PopOldest() (key K, v V, ok bool) {
	e := q.l.Front()
	if e == nil {
		return
	}
	q.l.PopElem(e)
	key, v = e.Value.key, e.Value.v
	delete(q.m, key)
	return key, v, true
}

// Clean removes every entry for which f returns true, walking from the least to
// the most recently used entry. It returns the number of removed entries.
// onEvict is called for each removed entry.
func (q *LRU[K, V]) Clean(f func(key K, v V) (remove bool)) (removed int) {
	e := q.l.Front()
	for e != nil {
		next := e.Next() // delElem clears the element's pointers, so save next first.
		key, v := e.Value.key, e.Value.v
		if f(key, v) {
			q.delElem(e)
			removed++
		}
		e = next
	}
	return removed
}

// Flush removes all entries without calling onEvict.
func (q *LRU[K, V]) Flush() {
	q.l = list.New[KV[K, V]]()
	q.m = make(map[K]*list.Elem[KV[K, V]])
}

// Get returns the value stored for key and marks it as the most recently used
// entry. ok is false if key is not present.
func (q *LRU[K, V]) Get(key K) (v V, ok bool) {
	e, ok := q.m[key]
	if !ok {
		return
	}
	q.l.PushBack(q.l.PopElem(e))
	return e.Value.v, true
}

// Len returns the number of entries in the LRU.
func (q *LRU[K, V]) Len() int {
	return q.l.Len()
}
