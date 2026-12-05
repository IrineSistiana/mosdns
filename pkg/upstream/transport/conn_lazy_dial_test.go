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

package transport

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestLazyDialUsesConfiguredTimeout(t *testing.T) {
	deadlines := make(chan time.Duration, 1)
	lc := newLazyDnsConn(func(ctx context.Context) (DnsConn, error) {
		deadline, ok := ctx.Deadline()
		if !ok {
			deadlines <- 0
		} else {
			deadlines <- time.Until(deadline)
		}
		return nil, errors.New("dial failed")
	}, time.Minute, 1, zap.NewNop())
	defer lc.Close()
	if remaining := <-deadlines; remaining < 30*time.Second || remaining > time.Minute {
		t.Fatalf("dial deadline remaining %v, want approximately one minute", remaining)
	}
}

func TestLazyDialFailedReservationDoesNotBlockNextReservation(t *testing.T) {
	allowDial := make(chan struct{})
	lc := newLazyDnsConn(func(context.Context) (DnsConn, error) {
		<-allowDial
		return nil, errors.New("dial failed")
	}, time.Second, 2, zap.NewNop())
	defer lc.Close()
	first, _ := lc.ReserveNewQuery()
	if first == nil {
		t.Fatal("failed to reserve while dialing")
	}
	close(allowDial)
	if _, err := first.ExchangeReserved(context.Background(), nil); err == nil {
		t.Fatal("expected dial error")
	}
	if _, closed := lc.ReserveNewQuery(); !closed {
		t.Fatal("failed dial should be closed")
	}
	// A failed reservation must not leave the wait group elevated.
	done := make(chan struct{})
	go func() { lc.earlyReserveCallWg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("failed reservation was not released")
	}
}
