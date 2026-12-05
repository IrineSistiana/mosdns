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
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/IrineSistiana/mosdns/v5/pkg/dnsutils"
	"github.com/miekg/dns"
)

const testTimeout = 5 * time.Second

type handledQuery struct {
	ctx  context.Context
	q    *dns.Msg
	meta QueryMeta
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for server")
		var zero T
		return zero
	}
}

func TestServeTCP(t *testing.T) {
	for _, useTLS := range []bool{false, true} {
		name := "tcp"
		if useTLS {
			name = "tls"
		}
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			var roots *x509.CertPool
			if useTLS {
				cert, _, _ := testCertificate(t)
				parsed, err := x509.ParseCertificate(cert.Certificate[0])
				if err != nil {
					t.Fatal(err)
				}
				roots = x509.NewCertPool()
				roots.AddCert(parsed)
				listener = tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{cert}})
			}
			seen := make(chan handledQuery, 2)
			release := make(chan struct{})
			defer close(release)
			serveDone := make(chan error, 1)
			go func() {
				serveDone <- ServeTCP(listener, handlerFunc(func(ctx context.Context, q *dns.Msg, meta QueryMeta) *dns.Msg {
					seen <- handledQuery{ctx, q, meta}
					<-release
					return reply(q)
				}), TCPServerOpts{IdleTimeout: time.Minute})
			}()
			var c net.Conn
			if useTLS {
				c, err = tls.DialWithDialer(&net.Dialer{Timeout: testTimeout}, "tcp4", listener.Addr().String(), &tls.Config{ServerName: "dns.example", RootCAs: roots})
			} else {
				c, err = net.Dial("tcp4", listener.Addr().String())
			}
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err := c.SetDeadline(time.Now().Add(testTimeout)); err != nil {
				t.Fatal(err)
			}
			for _, id := range []uint16{1, 2} {
				if _, err := dnsutils.WriteMsgToTCP(c, testQuery(id)); err != nil {
					t.Fatal(err)
				}
			}
			first, second := receive(t, seen), receive(t, seen)
			for _, got := range []handledQuery{first, second} {
				wantName := ""
				if useTLS {
					wantName = "dns.example"
				}
				if got.meta.ClientAddr != netip.MustParseAddr("127.0.0.1") || got.meta.ServerName != wantName || got.meta.FromUDP || got.meta.UrlPath != "" {
					t.Fatalf("unexpected metadata: %+v", got.meta)
				}
			}
			if first.q.Id == second.q.Id {
				t.Fatal("did not receive both pipelined queries")
			}
			// Release each query without closing the channel until cleanup.
			release <- struct{}{}
			release <- struct{}{}
			ids := map[uint16]bool{}
			for range 2 {
				resp, _, err := dnsutils.ReadMsgFromTCP(c)
				if err != nil {
					t.Fatal(err)
				}
				if !resp.Response {
					t.Fatal("not a response")
				}
				ids[resp.Id] = true
			}
			if !ids[1] || !ids[2] {
				t.Fatalf("response IDs: %v", ids)
			}
			if err := listener.Close(); err != nil {
				t.Fatal(err)
			}
			if err := receive(t, serveDone); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("listener error: %v", err)
			}
			receive(t, first.ctx.Done())
			if !errors.Is(context.Cause(first.ctx), context.Canceled) {
				t.Fatalf("completed query context cause: %v", context.Cause(first.ctx))
			}
		})
	}
}

func TestServeTCPNilResponseAndMalformedQuery(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	seen := make(chan handledQuery, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeTCP(listener, handlerFunc(func(ctx context.Context, q *dns.Msg, meta QueryMeta) *dns.Msg {
			seen <- handledQuery{ctx, q, meta}
			return nil
		}), TCPServerOpts{})
	}()
	for _, malformed := range []bool{true, false} {
		c, err := net.Dial("tcp4", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		if err := c.SetDeadline(time.Now().Add(testTimeout)); err != nil {
			t.Fatal(err)
		}
		if malformed {
			_, err = c.Write([]byte{0, 2, 1, 2})
		} else {
			_, err = dnsutils.WriteMsgToTCP(c, testQuery(7))
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := dnsutils.ReadMsgFromTCP(c); err == nil {
			t.Fatal("expected connection closure")
		} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			t.Fatalf("connection was not closed: %v", err)
		}
		c.Close()
	}
	got := receive(t, seen)
	if got.q.Id != 7 {
		t.Fatalf("handler received unexpected query: %v", got.q)
	}
	receive(t, got.ctx.Done())
	if !errors.Is(context.Cause(got.ctx), context.Canceled) {
		t.Fatalf("completed query context cause: %v", context.Cause(got.ctx))
	}
	listener.Close()
	if err := receive(t, done); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("listener error: %v", err)
	}
}

func TestServeTCPShutdownCancelsInFlightHandler(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	started := make(chan struct{})
	handlerDone := make(chan error, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeTCP(listener, handlerFunc(func(ctx context.Context, _ *dns.Msg, _ QueryMeta) *dns.Msg {
			close(started)
			<-ctx.Done()
			handlerDone <- context.Cause(ctx)
			return nil
		}), TCPServerOpts{})
	}()
	c, err := net.DialTimeout("tcp4", listener.Addr().String(), testTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := dnsutils.WriteMsgToTCP(c, testQuery(1)); err != nil {
		t.Fatal(err)
	}
	receive(t, started)
	listener.Close()
	if err := receive(t, done); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("listener error: %v", err)
	}
	if cause := receive(t, handlerDone); !errors.Is(cause, errListenerCtxCanceled) {
		t.Fatalf("handler cancellation cause: %v", cause)
	}
}
