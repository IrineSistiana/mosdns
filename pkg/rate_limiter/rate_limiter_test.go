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

package rate_limiter

import (
	"net/netip"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func mustAddr(t *testing.T, s string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(s)
	if err != nil {
		t.Fatalf("failed to parse addr %q: %v", s, err)
	}
	return a
}

func TestLimiter_Allow_BurstThenDeny(t *testing.T) {
	l := NewRateLimiter(rate.Limit(1), 2)
	defer l.Close()

	addr := mustAddr(t, "192.0.2.1")
	for i := 0; i < 2; i++ {
		if !l.Allow(addr) {
			t.Fatalf("request %d: expected allowed, got denied", i)
		}
	}
	if l.Allow(addr) {
		t.Fatal("expected request beyond burst to be denied")
	}
}

func TestLimiter_Allow_PerClientIsolation(t *testing.T) {
	l := NewRateLimiter(rate.Limit(1), 1)
	defer l.Close()

	a := mustAddr(t, "192.0.2.1")
	b := mustAddr(t, "192.0.2.2")

	if !l.Allow(a) {
		t.Fatal("first request from a: expected allowed")
	}
	if l.Allow(a) {
		t.Fatal("second request from a: expected denied")
	}
	// b has its own bucket and must not be affected by a.
	if !l.Allow(b) {
		t.Fatal("first request from b: expected allowed")
	}
}

func TestLimiter_Allow_Refill(t *testing.T) {
	// 10 qps with burst 1 means a token is refilled every 100ms.
	l := NewRateLimiter(rate.Limit(10), 1)
	defer l.Close()

	addr := mustAddr(t, "192.0.2.1")
	if !l.Allow(addr) {
		t.Fatal("first request: expected allowed")
	}
	if l.Allow(addr) {
		t.Fatal("immediate second request: expected denied")
	}

	// Wait comfortably longer than the 100ms refill time.
	time.Sleep(250 * time.Millisecond)
	if !l.Allow(addr) {
		t.Fatal("request after refill: expected allowed")
	}
}

func TestLimiter_Allow_MappedAndUnmappedAreDistinct(t *testing.T) {
	// Allow documents that callers must Unmap addresses. This test pins that
	// contract: a mapped and an unmapped form of the same address are tracked
	// as separate clients.
	l := NewRateLimiter(rate.Limit(1), 1)
	defer l.Close()

	unmapped := mustAddr(t, "192.0.2.1")
	mapped := mustAddr(t, "::ffff:192.0.2.1")

	if !l.Allow(unmapped) {
		t.Fatal("unmapped: expected allowed")
	}
	if !l.Allow(mapped) {
		t.Fatal("mapped: expected allowed, it must use a separate bucket")
	}
	if got := l.Len(); got != 2 {
		t.Fatalf("expected 2 entries, got %d", got)
	}
}

func TestLimiter_Len(t *testing.T) {
	l := NewRateLimiter(rate.Limit(1), 1)
	defer l.Close()

	if got := l.Len(); got != 0 {
		t.Fatalf("new limiter: expected 0 entries, got %d", got)
	}

	a := mustAddr(t, "192.0.2.1")
	l.Allow(a)
	l.Allow(a) // Same client must not create a second entry.
	if got := l.Len(); got != 1 {
		t.Fatalf("after repeated requests from one client: expected 1 entry, got %d", got)
	}

	l.Allow(mustAddr(t, "2001:db8::1"))
	if got := l.Len(); got != 2 {
		t.Fatalf("after a second client: expected 2 entries, got %d", got)
	}
}

func TestLimiter_doGc(t *testing.T) {
	l := NewRateLimiter(rate.Limit(1), 1)
	defer l.Close()

	a := mustAddr(t, "192.0.2.1")
	b := mustAddr(t, "2001:db8::1")
	l.Allow(a)
	l.Allow(b)
	if got := l.Len(); got != 2 {
		t.Fatalf("expected 2 entries before gc, got %d", got)
	}

	// Entries seen at "now" must survive a gc run at "now".
	l.doGc(time.Now(), gcInterval)
	if got := l.Len(); got != 2 {
		t.Fatalf("expected 2 entries after gc at current time, got %d", got)
	}

	// Entries idle for longer than maxIdle must be removed.
	l.doGc(time.Now().Add(gcInterval+time.Second), gcInterval)
	if got := l.Len(); got != 0 {
		t.Fatalf("expected 0 entries after gc past maxIdle, got %d", got)
	}
}

func TestLimiter_ForEach(t *testing.T) {
	l := NewRateLimiter(rate.Limit(1), 1)
	defer l.Close()

	addrs := []netip.Addr{
		mustAddr(t, "192.0.2.1"),
		mustAddr(t, "192.0.2.2"),
		mustAddr(t, "2001:db8::1"),
	}
	for _, a := range addrs {
		l.Allow(a)
	}

	seen := make(map[netip.Addr]bool)
	brk := l.ForEach(func(a netip.Addr, r *rate.Limiter) bool {
		if r == nil {
			t.Error("callback received a nil limiter")
		}
		seen[a] = true
		return false
	})
	if brk {
		t.Fatal("expected ForEach to return false when the callback never breaks")
	}
	if len(seen) != len(addrs) {
		t.Fatalf("expected to visit %d entries, visited %d", len(addrs), len(seen))
	}
	for _, a := range addrs {
		if !seen[a] {
			t.Errorf("entry %s was not visited", a)
		}
	}

	// Breaking must stop iteration and report true.
	visited := 0
	brk = l.ForEach(func(netip.Addr, *rate.Limiter) bool {
		visited++
		return true
	})
	if !brk {
		t.Fatal("expected ForEach to return true when the callback breaks")
	}
	if visited != 1 {
		t.Fatalf("expected iteration to stop after 1 callback, got %d", visited)
	}
}

func TestLimiter_ForEach_Reentrant(t *testing.T) {
	// The callback must be able to call back into the Limiter without
	// deadlocking. This would hang if ForEach held a shard lock while calling
	// the callback.
	l := NewRateLimiter(rate.Limit(1), 1)
	defer l.Close()

	a := mustAddr(t, "192.0.2.1")
	l.Allow(a)

	done := make(chan struct{})
	go func() {
		defer close(done)
		l.ForEach(func(addr netip.Addr, _ *rate.Limiter) bool {
			_ = l.Len()
			_ = l.Allow(addr)
			return false
		})
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ForEach deadlocked when the callback re-entered the Limiter")
	}
}

func TestLimiter_Close(t *testing.T) {
	l := NewRateLimiter(rate.Limit(1), 1)
	if err := l.Close(); err != nil {
		t.Fatalf("first Close returned an error: %v", err)
	}
	// Close must be idempotent.
	if err := l.Close(); err != nil {
		t.Fatalf("second Close returned an error: %v", err)
	}
}

func TestLimiter_Concurrent(t *testing.T) {
	l := NewRateLimiter(rate.Limit(1000), 1000)
	defer l.Close()

	addrs := []netip.Addr{
		mustAddr(t, "192.0.2.1"),
		mustAddr(t, "192.0.2.2"),
		mustAddr(t, "2001:db8::1"),
		mustAddr(t, "2001:db8::2"),
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				l.Allow(addrs[(i+j)%len(addrs)])
				_ = l.Len()
				l.ForEach(func(netip.Addr, *rate.Limiter) bool { return false })
			}
		}(i)
	}
	wg.Wait()

	if got := l.Len(); got != len(addrs) {
		t.Fatalf("expected %d entries, got %d", len(addrs), got)
	}
}

func Test_getTableShardIdx(t *testing.T) {
	addrs := []netip.Addr{
		mustAddr(t, "0.0.0.0"),
		mustAddr(t, "192.0.2.1"),
		mustAddr(t, "255.255.255.255"),
		mustAddr(t, "::"),
		mustAddr(t, "2001:db8::1"),
		mustAddr(t, "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"),
	}
	for _, a := range addrs {
		idx := getTableShardIdx(a)
		if idx < 0 || idx >= tableShards {
			t.Errorf("addr %s: shard index %d out of range [0, %d)", a, idx, tableShards)
		}
		if again := getTableShardIdx(a); again != idx {
			t.Errorf("addr %s: shard index is not deterministic: %d != %d", a, idx, again)
		}
	}
}

func BenchmarkLimiter_Allow(b *testing.B) {
	l := NewRateLimiter(rate.Inf, 1)
	defer l.Close()
	addr := netip.MustParseAddr("192.0.2.1")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.Allow(addr)
	}
}
