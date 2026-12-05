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

package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/IrineSistiana/mosdns/v5/pkg/dnsutils"
	"github.com/miekg/dns"
)

type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error   { close(l.done); return nil }
func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

func startPipeTCP(t *testing.T, idle time.Duration, h Handler) net.Conn {
	t.Helper()
	l := &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
	server, client := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- ServeTCP(l, h, TCPServerOpts{IdleTimeout: idle}) }()
	l.conns <- server
	t.Cleanup(func() {
		client.Close()
		l.Close()
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			t.Errorf("listener error: %v", err)
		}
	})
	return client
}

func writeQuery(t *testing.T, c net.Conn, id uint16) {
	t.Helper()
	if _, err := dnsutils.WriteMsgToTCP(c, testQuery(id)); err != nil {
		t.Fatal(err)
	}
}

func expectPipeClosed(t *testing.T, c net.Conn) {
	t.Helper()
	var b [1]byte
	if _, err := c.Read(b[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("expected closed connection, got %v", err)
	}
}

func TestTCPTimeoutInFlightAndIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const idle = time.Second
		release := make(chan struct{})
		started := make(chan uint16, 2)
		c := startPipeTCP(t, idle, handlerFunc(func(ctx context.Context, q *dns.Msg, _ QueryMeta) *dns.Msg {
			started <- q.Id
			select {
			case <-release:
				return reply(q)
			case <-ctx.Done():
				return nil
			}
		}))
		writeQuery(t, c, 1)
		writeQuery(t, c, 2)
		<-started
		<-started
		time.Sleep(3 * idle)
		close(release)
		ids := map[uint16]bool{}
		for range 2 {
			resp, _, err := dnsutils.ReadMsgFromTCP(c)
			if err != nil {
				t.Fatalf("in-flight response lost: %v", err)
			}
			ids[resp.Id] = true
		}
		if !ids[1] || !ids[2] {
			t.Fatalf("response IDs: %v", ids)
		}
		synctest.Wait()
		time.Sleep(2 * idle)
		expectPipeClosed(t, c)
	})
}

func TestTCPTimeoutPartialFrameDuringInFlight(t *testing.T) {
	for _, partial := range [][]byte{{0}, {0, 32, 1}} {
		t.Run(fmt.Sprintf("%d bytes", len(partial)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started := make(chan context.Context, 1)
				c := startPipeTCP(t, time.Second, handlerFunc(func(ctx context.Context, _ *dns.Msg, _ QueryMeta) *dns.Msg {
					started <- ctx
					<-ctx.Done()
					return nil
				}))
				writeQuery(t, c, 1)
				ctx := <-started
				time.Sleep(3 * time.Second)
				if _, err := c.Write(partial); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				time.Sleep(tcpFrameReadTimeout + time.Second)
				expectPipeClosed(t, c)
				<-ctx.Done()
				if !errors.Is(context.Cause(ctx), errConnectionCtxCanceled) {
					t.Fatalf("handler context cause: %v", context.Cause(ctx))
				}
			})
		})
	}
}

func TestTCPTimeoutFragmentedFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := startPipeTCP(t, time.Second, handlerFunc(func(_ context.Context, q *dns.Msg, _ QueryMeta) *dns.Msg {
			return reply(q)
		}))
		wire, err := dnsutils.PackTCPMsg(testQuery(7))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Write(wire[:1]); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(1500 * time.Millisecond)
		if _, err := c.Write(wire[1:]); err != nil {
			t.Fatalf("frame closed before its deadline: %v", err)
		}
		resp, _, err := dnsutils.ReadMsgFromTCP(c)
		if err != nil || resp.Id != 7 {
			t.Fatalf("response: %v, %v", resp, err)
		}
	})
}

func TestTCPTimeoutIdleBeginsAfterResponseWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		c := startPipeTCP(t, time.Second, handlerFunc(func(_ context.Context, q *dns.Msg, _ QueryMeta) *dns.Msg {
			close(started)
			return reply(q)
		}))
		writeQuery(t, c, 1)
		<-started
		synctest.Wait()
		time.Sleep(3 * time.Second)
		resp, _, err := dnsutils.ReadMsgFromTCP(c)
		if err != nil || resp.Id != 1 {
			t.Fatalf("response lost while write pending: %v, %v", resp, err)
		}
		synctest.Wait()
		time.Sleep(2 * time.Second)
		expectPipeClosed(t, c)
	})
}

func TestTCPTimeoutBlockedWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		c := startPipeTCP(t, time.Minute, handlerFunc(func(_ context.Context, q *dns.Msg, _ QueryMeta) *dns.Msg {
			close(started)
			return reply(q)
		}))
		writeQuery(t, c, 1)
		<-started
		synctest.Wait()
		time.Sleep(tcpWriteTimeout + time.Second)
		expectPipeClosed(t, c)
	})
}

func TestTCPTimeoutFirstQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := startPipeTCP(t, time.Minute, handlerFunc(func(_ context.Context, _ *dns.Msg, _ QueryMeta) *dns.Msg {
			t.Error("unexpected request")
			return nil
		}))
		synctest.Wait()
		time.Sleep(tcpFirstReadTimeout + time.Second)
		expectPipeClosed(t, c)
	})
}

func TestTCPTimeoutInFlightEndsBeforeFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		started := make(chan struct{})
		c := startPipeTCP(t, 200*time.Millisecond, handlerFunc(func(_ context.Context, q *dns.Msg, _ QueryMeta) *dns.Msg {
			if q.Id == 1 {
				close(started)
				<-release
			}
			return reply(q)
		}))
		writeQuery(t, c, 1)
		<-started
		wire, err := dnsutils.PackTCPMsg(testQuery(2))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Write(wire[:1]); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		close(release)
		if _, _, err := dnsutils.ReadMsgFromTCP(c); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(time.Second)
		if _, err := c.Write(wire[1:]); err != nil {
			t.Fatalf("idle deadline replaced the frame deadline: %v", err)
		}
		resp, _, err := dnsutils.ReadMsgFromTCP(c)
		if err != nil || resp.Id != 2 {
			t.Fatalf("response: %v, %v", resp, err)
		}
	})
}

func TestTCPTimeoutInFlightOnListenerShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
		server, client := net.Pipe()
		defer client.Close()
		started := make(chan context.Context, 1)
		done := make(chan error, 1)
		go func() {
			done <- ServeTCP(l, handlerFunc(func(ctx context.Context, _ *dns.Msg, _ QueryMeta) *dns.Msg {
				started <- ctx
				<-ctx.Done()
				return nil
			}), TCPServerOpts{IdleTimeout: time.Second})
		}()
		l.conns <- server
		writeQuery(t, client, 1)
		ctx := <-started
		l.Close()
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			t.Fatalf("listener error: %v", err)
		}
		<-ctx.Done()
		if !errors.Is(context.Cause(ctx), errListenerCtxCanceled) {
			t.Fatalf("cancellation cause: %v", context.Cause(ctx))
		}
		expectPipeClosed(t, client)
	})
}

func TestTCPTimeoutClientCloseCancelsInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan context.Context, 1)
		c := startPipeTCP(t, time.Second, handlerFunc(func(ctx context.Context, _ *dns.Msg, _ QueryMeta) *dns.Msg {
			started <- ctx
			<-ctx.Done()
			return nil
		}))
		writeQuery(t, c, 1)
		ctx := <-started
		c.Close()
		<-ctx.Done()
		if !errors.Is(context.Cause(ctx), errConnectionCtxCanceled) {
			t.Fatalf("cancellation cause: %v", context.Cause(ctx))
		}
	})
}

func TestTCPTimeoutUncooperativeHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		defer close(release)
		c := startPipeTCP(t, time.Second, handlerFunc(func(_ context.Context, q *dns.Msg, _ QueryMeta) *dns.Msg {
			close(started)
			<-release
			return reply(q)
		}))
		writeQuery(t, c, 1)
		<-started
		time.Sleep(tcpHandlerTimeout + time.Second)
		expectPipeClosed(t, c)
	})
}

func TestTCPTimeoutHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan context.Context, 1)
		c := startPipeTCP(t, time.Second, handlerFunc(func(ctx context.Context, _ *dns.Msg, _ QueryMeta) *dns.Msg {
			started <- ctx
			<-ctx.Done()
			return nil
		}))
		writeQuery(t, c, 1)
		ctx := <-started
		time.Sleep(35 * time.Second)
		expectPipeClosed(t, c)
		if !errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			t.Fatalf("handler context cause: %v", context.Cause(ctx))
		}
	})
}
