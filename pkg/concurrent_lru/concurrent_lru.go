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

// Package concurrent_lru provides concurrency-safe LRU caches.
//
// ShardedLRU spreads keys over several independently locked LRUs to reduce lock
// contention. ConcurrentLRU is a single lock-protected LRU.
package concurrent_lru

import (
	"fmt"
	"sync"

	"github.com/IrineSistiana/mosdns/v5/pkg/lru"
)

// Hashable is a key that can be mapped to a shard.
type Hashable interface {
	comparable
	Sum() uint64
}

// ShardedLRU is a set of LRUs selected by key hash.
// It is safe for concurrent use.
type ShardedLRU[K Hashable, V any] struct {
	l []*ConcurrentLRU[K, V]
}

// NewShardedLRU returns a ShardedLRU with shardNum shards, each holding at most
// maxSizePerShard entries. onEvict is passed to every shard; see lru.NewLRU for
// when it is called.
//
// It panics if shardNum or maxSizePerShard is not positive.
func NewShardedLRU[K Hashable, V any](
	shardNum, maxSizePerShard int,
	onEvict func(key K, v V),
) *ShardedLRU[K, V] {
	if shardNum <= 0 {
		panic(fmt.Sprintf("concurrent_lru: invalid shard number: %d", shardNum))
	}
	if maxSizePerShard <= 0 {
		panic(fmt.Sprintf("concurrent_lru: invalid max size per shard: %d", maxSizePerShard))
	}

	cl := &ShardedLRU[K, V]{
		l: make([]*ConcurrentLRU[K, V], 0, shardNum),
	}

	for i := 0; i < shardNum; i++ {
		cl.l = append(cl.l, NewConcurrentLRU[K, V](maxSizePerShard, onEvict))
	}

	return cl
}

// Add inserts or updates key in its shard, evicting the least-recently-used
// entry of that shard if it is full.
func (c *ShardedLRU[K, V]) Add(key K, v V) {
	sl := c.getShard(key)
	sl.Add(key, v)
}

// Del removes key from its shard. It is a no-op if key is not present.
func (c *ShardedLRU[K, V]) Del(key K) {
	sl := c.getShard(key)
	sl.Del(key)
}

// Clean removes every entry for which f returns true from all shards and
// returns the number of removed entries.
func (c *ShardedLRU[K, V]) Clean(f func(key K, v V) (remove bool)) (removed int) {
	for _, l := range c.l {
		removed += l.Clean(f)
	}
	return removed
}

// Flush removes all entries from all shards without calling onEvict.
func (c *ShardedLRU[K, V]) Flush() {
	for _, l := range c.l {
		l.Flush()
	}
}

// Get returns the value stored for key and marks it as the most recently used
// entry of its shard. ok is false if key is not present.
func (c *ShardedLRU[K, V]) Get(key K) (v V, ok bool) {
	sl := c.getShard(key)
	v, ok = sl.Get(key)
	return
}

// Len returns the total number of entries across all shards.
func (c *ShardedLRU[K, V]) Len() int {
	sum := 0
	for _, l := range c.l {
		sum += l.Len()
	}
	return sum
}

func (c *ShardedLRU[K, V]) shardNum() int {
	return len(c.l)
}

func (c *ShardedLRU[K, V]) getShard(key K) *ConcurrentLRU[K, V] {
	return c.l[key.Sum()%uint64(c.shardNum())]
}

// ConcurrentLRU is a lru.LRU protected by a mutex.
// It is safe for concurrent use.
type ConcurrentLRU[K comparable, V any] struct {
	sync.Mutex
	lru *lru.LRU[K, V]
}

// NewConcurrentLRU returns a ConcurrentLRU that holds at most maxSize entries.
// onEvict is passed to the underlying lru.LRU; see lru.NewLRU for when it is
// called.
//
// It panics if maxSize is not positive.
func NewConcurrentLRU[K comparable, V any](maxSize int, onEvict func(key K, v V)) *ConcurrentLRU[K, V] {
	return &ConcurrentLRU[K, V]{
		lru: lru.NewLRU[K, V](maxSize, onEvict),
	}
}

// NewConecurrentLRU is a misspelled alias of NewConcurrentLRU.
//
// Deprecated: use NewConcurrentLRU.
func NewConecurrentLRU[K comparable, V any](maxSize int, onEvict func(key K, v V)) *ConcurrentLRU[K, V] {
	return NewConcurrentLRU[K, V](maxSize, onEvict)
}

// Add inserts or updates key, evicting the least-recently-used entry if the
// LRU is full.
func (c *ConcurrentLRU[K, V]) Add(key K, v V) {
	c.Lock()
	defer c.Unlock()

	c.lru.Add(key, v)
}

// Del removes key. It is a no-op if key is not present.
func (c *ConcurrentLRU[K, V]) Del(key K) {
	c.Lock()
	defer c.Unlock()

	c.lru.Del(key)
}

// Clean removes every entry for which f returns true and returns the number of
// removed entries.
func (c *ConcurrentLRU[K, V]) Clean(f func(key K, v V) (remove bool)) (removed int) {
	c.Lock()
	defer c.Unlock()

	return c.lru.Clean(f)
}

// Flush removes all entries without calling onEvict.
func (c *ConcurrentLRU[K, V]) Flush() {
	c.Lock()
	defer c.Unlock()
	c.lru.Flush()
}

// Get returns the value stored for key and marks it as the most recently used
// entry. ok is false if key is not present.
func (c *ConcurrentLRU[K, V]) Get(key K) (v V, ok bool) {
	c.Lock()
	defer c.Unlock()

	v, ok = c.lru.Get(key)
	return
}

// Len returns the number of entries in the LRU.
func (c *ConcurrentLRU[K, V]) Len() int {
	c.Lock()
	defer c.Unlock()

	return c.lru.Len()
}
