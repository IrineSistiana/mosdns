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
	"sync/atomic"
	"testing"
	"time"

	"github.com/IrineSistiana/mosdns/v5/pkg/dnsutils"
	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"
)

// startDoQServer starts a DoQ server that serves h and returns its address and
// certificate. The server is closed when the test finishes.
func startDoQServer(t *testing.T, h Handler) (net.Addr, tls.Certificate) {
	t.Helper()
	cert, _, _ := testCertificate(t)
	serverSocket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := quic.Listen(serverSocket, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"doq"}}, nil)
	if err != nil {
		serverSocket.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		listener.Close()
		serverSocket.Close()
	})
	go func() {
		// The error is expected when the listener is closed.
		_ = ServeDoQ(listener, h, DoQServerOpts{IdleTimeout: time.Minute})
	}()
	return listener.Addr(), cert
}

// dialDoQ dials a DoQ server. The connection is closed when the test finishes.
func dialDoQ(t *testing.T, addr net.Addr, cert tls.Certificate) (*quic.Conn, context.Context) {
	t.Helper()
	clientSocket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clientSocket.Close() })

	pool := x509.NewCertPool()
	parsed, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pool.AddCert(parsed)

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	t.Cleanup(cancel)
	conn, err := quic.Dial(ctx, clientSocket, addr, &tls.Config{RootCAs: pool, ServerName: "dns.example", NextProtos: []string{"doq"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseWithError(0, "") })
	return conn, ctx
}

// writeDoQStream opens a new stream, writes payload, and sends the STREAM FIN.
func writeDoQStream(t *testing.T, ctx context.Context, conn *quic.Conn, payload []byte) *quic.Stream {
	t.Helper()
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SetDeadline(time.Now().Add(testTimeout)); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	return stream
}

// testDoQQuery returns a DoQ query for name. RFC 9250 4.2.1 requires the
// message ID to be 0.
func testDoQQuery(name string) *dns.Msg {
	m := new(dns.Msg)
	m.SetQuestion(name, dns.TypeA)
	m.Id = 0
	return m
}

func TestServeDoQ(t *testing.T) {
	seen := make(chan handledQuery, 2)
	addr, cert := startDoQServer(t, handlerFunc(func(ctx context.Context, q *dns.Msg, meta QueryMeta) *dns.Msg {
		seen <- handledQuery{ctx, q, meta}
		if q.Question[0].Name == "drop.example." {
			return nil
		}
		resp := reply(q)
		// The server must force the response ID to 0 regardless of what the
		// handler returned.
		resp.Id = 0xbeef
		return resp
	}))
	conn, ctx := dialDoQ(t, addr, cert)

	// A payload that is too short to be a DNS message.
	stream := writeDoQStream(t, ctx, conn, []byte{0, 2, 1, 2})
	if _, _, err := dnsutils.ReadMsgFromTCP(stream); err == nil {
		t.Fatal("expected stream closure without a response")
	} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatalf("stream was not closed: %v", err)
	}

	// A valid query.
	query := testDoQQuery("example.org.")
	payload, err := dnsutils.PackTCPMsg(query)
	if err != nil {
		t.Fatal(err)
	}
	stream = writeDoQStream(t, ctx, conn, payload)
	resp, _, err := dnsutils.ReadMsgFromTCP(stream)
	if err != nil {
		t.Fatalf("failed to read response: %v", err)
	}
	if !resp.Response || resp.Id != 0 {
		t.Fatalf("unexpected response: %v", resp)
	}

	// Handler returns no response.
	query = testDoQQuery("drop.example.")
	payload, err = dnsutils.PackTCPMsg(query)
	if err != nil {
		t.Fatal(err)
	}
	stream = writeDoQStream(t, ctx, conn, payload)
	if _, _, err := dnsutils.ReadMsgFromTCP(stream); err == nil {
		t.Fatal("expected stream closure without a response")
	} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatalf("stream was not closed: %v", err)
	}

	first, second := receive(t, seen), receive(t, seen)
	if first.q.Id != 0 || second.q.Id != 0 {
		t.Fatalf("unexpected query IDs: %d, %d", first.q.Id, second.q.Id)
	}
	if first.q.Question[0].Name != "example.org." || second.q.Question[0].Name != "drop.example." {
		t.Fatalf("unexpected questions: %s, %s", first.q.Question[0].Name, second.q.Question[0].Name)
	}
	for _, got := range []handledQuery{first, second} {
		if got.meta.ClientAddr != netip.MustParseAddr("127.0.0.1") || got.meta.ServerName != "dns.example" || got.meta.FromUDP || got.meta.UrlPath != "" {
			t.Fatalf("metadata: %+v", got.meta)
		}
	}
}

func TestServeDoQ_RejectsNonZeroMsgID(t *testing.T) {
	var handled atomic.Int32
	addr, cert := startDoQServer(t, handlerFunc(func(ctx context.Context, q *dns.Msg, meta QueryMeta) *dns.Msg {
		handled.Add(1)
		return reply(q)
	}))
	conn, ctx := dialDoQ(t, addr, cert)

	query := testDoQQuery("example.org.")
	query.Id = 0x1234
	payload, err := dnsutils.PackTCPMsg(query)
	if err != nil {
		t.Fatal(err)
	}
	stream := writeDoQStream(t, ctx, conn, payload)
	// The server should abort the connection, so no response is sent.
	if _, _, err := dnsutils.ReadMsgFromTCP(stream); err == nil {
		t.Fatal("expected the connection to be closed without a response")
	}

	receive(t, conn.Context().Done())
	cause := context.Cause(conn.Context())
	var appErr *quic.ApplicationError
	if !errors.As(cause, &appErr) {
		t.Fatalf("expected an application error, got %v", cause)
	}
	if !appErr.Remote || appErr.ErrorCode != doqProtocolError {
		t.Fatalf("unexpected error: %v", appErr)
	}
	if n := handled.Load(); n != 0 {
		t.Fatalf("handler was called %d times for a protocol violation", n)
	}
}

func TestServeDoQ_ListenerCloseCancelsConnContext(t *testing.T) {
	cert, _, _ := testCertificate(t)
	serverSocket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer serverSocket.Close()
	listener, err := quic.Listen(serverSocket, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"doq"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan handledQuery, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeDoQ(listener, handlerFunc(func(ctx context.Context, q *dns.Msg, meta QueryMeta) *dns.Msg {
			seen <- handledQuery{ctx, q, meta}
			return reply(q)
		}), DoQServerOpts{IdleTimeout: time.Minute})
	}()

	conn, ctx := dialDoQ(t, listener.Addr(), cert)
	payload, err := dnsutils.PackTCPMsg(testDoQQuery("example.org."))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := dnsutils.ReadMsgFromTCP(writeDoQStream(t, ctx, conn, payload)); err != nil {
		t.Fatalf("failed to read response: %v", err)
	}
	got := receive(t, seen)

	listener.Close()
	if err := receive(t, done); err == nil {
		t.Fatal("expected listener error")
	}
	receive(t, got.ctx.Done())
	if !errors.Is(context.Cause(got.ctx), errListenerCtxCanceled) {
		t.Fatalf("context cause: %v", context.Cause(got.ctx))
	}
}
