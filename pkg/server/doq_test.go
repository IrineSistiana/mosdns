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
	"github.com/quic-go/quic-go"
)

func TestServeDoQ(t *testing.T) {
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
	defer listener.Close()
	seen := make(chan handledQuery, 2)
	done := make(chan error, 1)
	go func() {
		done <- ServeDoQ(listener, handlerFunc(func(ctx context.Context, q *dns.Msg, meta QueryMeta) *dns.Msg {
			seen <- handledQuery{ctx, q, meta}
			if q.Id == 2 {
				return nil
			}
			return reply(q)
		}), DoQServerOpts{IdleTimeout: time.Minute})
	}()
	clientSocket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer clientSocket.Close()
	pool := x509.NewCertPool()
	parsed, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pool.AddCert(parsed)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	conn, err := quic.Dial(ctx, clientSocket, listener.Addr(), &tls.Config{RootCAs: pool, ServerName: "dns.example", NextProtos: []string{"doq"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseWithError(0, "")
	for _, id := range []uint16{0, 1, 2} {
		stream, err := conn.OpenStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := stream.SetDeadline(time.Now().Add(testTimeout)); err != nil {
			t.Fatal(err)
		}
		if id == 0 {
			_, err = stream.Write([]byte{0, 2, 1, 2})
		} else {
			_, err = dnsutils.WriteMsgToTCP(stream, testQuery(id))
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := stream.Close(); err != nil {
			t.Fatal(err)
		}
		resp, _, err := dnsutils.ReadMsgFromTCP(stream)
		if id == 1 {
			if err != nil || !resp.Response || resp.Id != id {
				t.Fatalf("response: %v, %v", resp, err)
			}
		} else if err == nil {
			t.Fatal("expected stream closure without a response")
		} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			t.Fatalf("stream was not closed: %v", err)
		}
	}
	first, second := receive(t, seen), receive(t, seen)
	if first.q.Id != 1 || second.q.Id != 2 {
		t.Fatalf("unexpected query IDs: %d, %d", first.q.Id, second.q.Id)
	}
	for _, got := range []handledQuery{first, second} {
		if got.meta.ClientAddr != netip.MustParseAddr("127.0.0.1") || got.meta.ServerName != "dns.example" || got.meta.FromUDP || got.meta.UrlPath != "" {
			t.Fatalf("metadata: %+v", got.meta)
		}
	}
	listener.Close()
	if err := receive(t, done); err == nil {
		t.Fatal("expected listener error")
	}
	receive(t, first.ctx.Done())
	if !errors.Is(context.Cause(first.ctx), errListenerCtxCanceled) {
		t.Fatalf("context cause: %v", context.Cause(first.ctx))
	}
}
