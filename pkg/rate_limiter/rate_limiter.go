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

// Package rate_limiter implements a concurrent-safe, per-client token bucket
// rate limiter. Each distinct client address gets its own bucket, and idle
// buckets are periodically garbage collected so that the table does not grow
// without bound.
package rate_limiter

import (
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	// tableShards is the number of shards the client table is split into.
	tableShards = 32
	// gcInterval is how often idle client entries are removed.
	gcInterval = time.Minute
)

// Limiter is a per-client rate limiter. It is safe for concurrent use.
//
// A Limiter must be created with NewRateLimiter. The zero value is not usable.
type Limiter struct {
	// Limit and Burst are read-only. They are the parameters used to create
	// the per-client buckets and must not be modified after NewRateLimiter
	// returns.
	Limit rate.Limit
	Burst int

	closeOnce   sync.Once
	closeNotify chan struct{}
	tables      [tableShards]*tableShard
}

// tableShard is one shard of the client table. Splitting the table reduces
// lock contention between clients that hash to different shards.
type tableShard struct {
	m     sync.Mutex
	table map[netip.Addr]*limiterEntry
}

// limiterEntry is the per-client state stored in a tableShard.
type limiterEntry struct {
	l        *rate.Limiter
	lastSeen time.Time
}

// NewRateLimiter creates a new client rate limiter.
//
// limit and burst should be greater than zero. See rate.Limiter for details.
//
// Limiter runs an internal garbage collector that removes idle client entries
// every minute. If the token refill time (burst/limit) is greater than one
// minute, the actual average qps limit may be higher than expected, because an
// idle client's state may be deleted and re-initialized with a full burst.
//
// The returned Limiter starts a background goroutine. Call Close to stop it.
func NewRateLimiter(limit rate.Limit, burst int) *Limiter {
	l := &Limiter{
		Limit:       limit,
		Burst:       burst,
		closeNotify: make(chan struct{}),
	}

	for i := range l.tables {
		l.tables[i] = &tableShard{table: make(map[netip.Addr]*limiterEntry)}
	}

	go l.gcLoop()
	return l
}

// Allow reports whether a query from unmappedAddr is allowed to proceed.
//
// unmappedAddr must be an unmapped address, i.e. an IPv4-mapped IPv6 address
// (::ffff:a.b.c.d) must be converted with netip.Addr.Unmap first. Otherwise
// the same client may be tracked under two different keys.
//
// A new bucket, initially full, is created for an address that has not been
// seen before.
func (l *Limiter) Allow(unmappedAddr netip.Addr) bool {
	now := time.Now()
	shard := l.getTableShard(unmappedAddr)
	shard.m.Lock()
	e, ok := shard.table[unmappedAddr]
	if !ok {
		e = &limiterEntry{
			l:        rate.NewLimiter(l.Limit, l.Burst),
			lastSeen: now,
		}
		shard.table[unmappedAddr] = e
	}
	e.lastSeen = now
	shard.m.Unlock()
	clientLimiter := e.l
	return clientLimiter.AllowN(now, 1)
}

// Close stops the internal garbage collector. It is safe to call Close more
// than once. Close does not wait for the garbage collector goroutine to exit.
func (l *Limiter) Close() error {
	l.closeOnce.Do(func() {
		close(l.closeNotify)
	})
	return nil
}

func (l *Limiter) gcLoop() {
	ticker := time.NewTicker(gcInterval)
	defer ticker.Stop()

	for {
		select {
		case <-l.closeNotify:
			return
		case now := <-ticker.C:
			l.doGc(now, gcInterval)
		}
	}
}

// doGc removes entries that have not been seen for longer than maxIdle.
func (l *Limiter) doGc(now time.Time, maxIdle time.Duration) {
	for _, shard := range l.tables {
		shard.m.Lock()
		for a, e := range shard.table {
			if now.Sub(e.lastSeen) > maxIdle {
				delete(shard.table, a)
			}
		}
		shard.m.Unlock()
	}
}

func (l *Limiter) getTableShard(unmappedAddr netip.Addr) *tableShard {
	return l.tables[getTableShardIdx(unmappedAddr)]
}

// ForEach calls doFunc for every tracked client address and its bucket. If
// doFunc returns true, iteration stops and ForEach returns true. Otherwise
// ForEach returns false after visiting all entries.
//
// doFunc is called without holding any internal lock, so it may safely call
// back into the Limiter (for example Len or Allow). The bucket passed to
// doFunc is shared with the Limiter and must not be modified.
func (l *Limiter) ForEach(doFunc func(unmappedAddr netip.Addr, r *rate.Limiter) (doBreak bool)) (doBreak bool) {
	for _, shard := range l.tables {
		shard.m.Lock()
		// Snapshot the shard so that doFunc is not called while the lock is
		// held. This keeps ForEach safe against callbacks that re-enter the
		// Limiter and avoids blocking Allow for the duration of the callback.
		snapshot := make(map[netip.Addr]*rate.Limiter, len(shard.table))
		for a, e := range shard.table {
			snapshot[a] = e.l
		}
		shard.m.Unlock()

		for a, r := range snapshot {
			if doFunc(a, r) {
				return true
			}
		}
	}
	return false
}

// Len returns the current number of tracked client entries.
func (l *Limiter) Len() int {
	n := 0
	for _, shard := range l.tables {
		shard.m.Lock()
		n += len(shard.table)
		shard.m.Unlock()
	}
	return n
}

// getTableShardIdx returns the shard index for unmappedAddr. It XORs the bytes
// of the address, which is cheap and spreads sequential addresses across
// shards reasonably well.
func getTableShardIdx(unmappedAddr netip.Addr) int {
	var i byte
	if unmappedAddr.Is4() {
		for _, b := range unmappedAddr.As4() {
			i ^= b
		}
	} else {
		for _, b := range unmappedAddr.As16() {
			i ^= b
		}
	}
	return int(i % tableShards)
}
