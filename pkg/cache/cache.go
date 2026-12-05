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

// Package cache implements a size-bounded, concurrent-safe key-value cache with
// per-entry expiration.
package cache

import (
	"sync/atomic"
	"time"

	"github.com/IrineSistiana/mosdns/v5/pkg/concurrent_lru"
	"github.com/IrineSistiana/mosdns/v5/pkg/concurrent_map"
	"github.com/IrineSistiana/mosdns/v5/pkg/utils"
)

const (
	defaultCleanerInterval = time.Second * 10

	// minSize is the smallest size New accepts. Sizes below it would make the
	// underlying sharded map effectively unbounded (the per-shard limit would
	// round down to zero), so they are rounded up instead.
	minSize = 1024
)

// Key is a cache key. Sum must be stable for the lifetime of the key and
// distribute keys evenly across shards.
type Key interface {
	concurrent_lru.Hashable
}

// Value is a cache value. There is no restriction on it.
type Value interface {
	any
}

// Cache is a size-bounded map cache that stores values in memory.
// It is safe for concurrent use.
type Cache[K Key, V Value] struct {
	closed      atomic.Bool
	closeNotify chan struct{}
	m           *concurrent_map.Map[K, *elem[V]]
}

// Opts configures a Cache.
type Opts struct {
	// Size is the maximum number of entries. Values below minSize (1024) are
	// rounded up to minSize. A zero value means the default of 1024.
	Size int
	// CleanerInterval is how often expired entries are swept. A zero or
	// negative value means defaultCleanerInterval.
	CleanerInterval time.Duration
}

func (opts *Opts) init() {
	utils.SetDefaultNum(&opts.Size, 1024)
	utils.SetDefaultUnsignNum(&opts.CleanerInterval, defaultCleanerInterval)
	if opts.Size < minSize {
		opts.Size = minSize
	}
}

type elem[V Value] struct {
	v              V
	expirationTime time.Time
}

// New initializes a Cache and starts its background cleaner.
// The caller must call Close to stop the cleaner.
//
// The minimum size is 1024: smaller values are rounded up, and a zero Size uses
// the default. If CleanerInterval is not positive, a default interval is used.
func New[K Key, V Value](opts Opts) *Cache[K, V] {
	opts.init()
	c := &Cache[K, V]{
		closeNotify: make(chan struct{}),
		m:           concurrent_map.NewMapCache[K, *elem[V]](opts.Size),
	}
	go c.gcLoop(opts.CleanerInterval)
	return c
}

// Close stops the background cleaner. It is safe to call Close multiple times.
func (c *Cache[K, V]) Close() error {
	if ok := c.closed.CompareAndSwap(false, true); ok {
		close(c.closeNotify)
	}
	return nil
}

// Get returns the value stored for key and its expiration time. ok is false if
// key is not present or has expired.
func (c *Cache[K, V]) Get(key K) (v V, expirationTime time.Time, ok bool) {
	e, hasEntry := c.m.Get(key)
	if !hasEntry {
		return
	}
	if e.expirationTime.Before(time.Now()) {
		// Drop the entry, but only if it is still the expired element that was
		// read above: a concurrent Store may have replaced it with a fresh one.
		c.m.TestAndSet(key, func(cur *elem[V], exists bool) (*elem[V], bool, bool) {
			return nil, false, exists && cur == e
		})
		return
	}
	return e.v, e.expirationTime, true
}

// Range calls f for every entry currently stored, including entries that have
// expired but have not been swept yet. If f returns an error, iteration stops
// and Range returns that error.
//
// f runs while the underlying shard is locked; it must not call back into c.
func (c *Cache[K, V]) Range(f func(key K, v V, expirationTime time.Time) error) error {
	cf := func(key K, v *elem[V]) (newV *elem[V], setV bool, delV bool, err error) {
		return nil, false, false, f(key, v.v, v.expirationTime)
	}
	return c.m.RangeDo(cf)
}

// Store stores v under key until expirationTime. If expirationTime is not after
// the current time, Store does nothing.
func (c *Cache[K, V]) Store(key K, v V, expirationTime time.Time) {
	now := time.Now()
	if now.After(expirationTime) {
		return
	}

	c.m.Set(key, &elem[V]{
		v:              v,
		expirationTime: expirationTime,
	})
}

func (c *Cache[K, V]) gcLoop(interval time.Duration) {
	if interval <= 0 {
		interval = defaultCleanerInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.closeNotify:
			return
		case now := <-ticker.C:
			c.gc(now)
		}
	}
}

// gc removes all entries that expired strictly before now. An entry whose
// expiration time is exactly now is still considered live, matching Get.
func (c *Cache[K, V]) gc(now time.Time) {
	f := func(key K, v *elem[V]) (newV *elem[V], setV, delV bool, err error) {
		return nil, false, now.After(v.expirationTime), nil
	}
	_ = c.m.RangeDo(f)
}

// Len returns the current number of stored entries, including expired entries
// that have not been swept yet.
func (c *Cache[K, V]) Len() int {
	return c.m.Len()
}

// Flush removes all stored entries.
func (c *Cache[K, V]) Flush() {
	c.m.Flush()
}
