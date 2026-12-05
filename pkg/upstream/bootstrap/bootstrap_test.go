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

package bootstrap

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
	"go.uber.org/zap"
)

func TestNewValidation(t *testing.T) {
	server := netip.MustParseAddrPort("127.0.0.1:53")
	for _, tt := range []struct {
		server  netip.AddrPort
		version int
		wantErr bool
	}{
		{server: server, version: 0},
		{server: server, version: 4},
		{server: server, version: 6},
		{server: server, version: 5, wantErr: true},
		{version: 4, wantErr: true},
	} {
		_, err := New("example.test", 443, tt.server, tt.version, zap.NewNop())
		if (err != nil) != tt.wantErr {
			t.Errorf("New(%v, %d): error %v, want error %v", tt.server, tt.version, err, tt.wantErr)
		}
	}
}

func TestResolveAndCache(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &dns.Server{PacketConn: conn, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		r := new(dns.Msg)
		r.SetReply(q)
		r.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.IPv4(192, 0, 2, 1)}}
		_ = w.WriteMsg(r)
	})}
	go server.ActivateAndServe()
	t.Cleanup(func() { _ = server.Shutdown(); _ = conn.Close() })
	bs, err := New("example.test", 443, netip.MustParseAddrPort(conn.LocalAddr().String()), 4, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i := 0; i < 2; i++ {
		got, err := bs.GetAddrPortStr(ctx)
		if err != nil || got != "192.0.2.1:443" {
			t.Fatalf("GetAddrPortStr() = %q, %v", got, err)
		}
	}
}

func TestResolveCanceled(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	bs, err := New("example.test", 443, netip.MustParseAddrPort(conn.LocalAddr().String()), 4, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = bs.resolve(ctx, dns.TypeA)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("resolve error = %v, want canceled", err)
	}
}

func TestResolveIgnoresUnmatchedResponses(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*dns.Msg)
	}{
		{"id", func(r *dns.Msg) { r.Id++ }},
		{"query flag", func(r *dns.Msg) { r.Response = false }},
		{"opcode", func(r *dns.Msg) { r.Opcode = dns.OpcodeStatus }},
		{"missing question", func(r *dns.Msg) { r.Question = nil }},
		{"extra question", func(r *dns.Msg) { r.Question = append(r.Question, r.Question[0]) }},
		{"name", func(r *dns.Msg) { r.Question[0].Name = "other.test." }},
		{"type", func(r *dns.Msg) { r.Question[0].Qtype = dns.TypeAAAA }},
		{"class", func(r *dns.Msg) { r.Question[0].Qclass = dns.ClassCHAOS }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := &dns.Server{PacketConn: conn, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
				bad := new(dns.Msg)
				bad.SetReply(q)
				bad.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 1}, A: net.IPv4(192, 0, 2, 99)}}
				tt.change(bad)
				_ = w.WriteMsg(bad)
				good := new(dns.Msg)
				good.SetReply(q)
				good.Question[0].Name = strings.ToUpper(good.Question[0].Name)
				good.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 42}, A: net.IPv4(192, 0, 2, 1)}}
				_ = w.WriteMsg(good)
			})}
			go server.ActivateAndServe()
			t.Cleanup(func() { _ = server.Shutdown(); _ = conn.Close() })
			bs, err := New("example.test", 443, netip.MustParseAddrPort(conn.LocalAddr().String()), 4, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			addr, ttl, err := bs.resolve(ctx, dns.TypeA)
			if err != nil || addr != netip.MustParseAddr("192.0.2.1") || ttl != 42 {
				t.Fatalf("resolve = %v, %d, %v", addr, ttl, err)
			}
		})
	}
}

func TestResolveCanceledAfterUnmatchedResponse(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	responded := make(chan struct{}, 1)
	server := &dns.Server{PacketConn: conn, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		r := new(dns.Msg)
		r.SetReply(q)
		r.Id++
		_ = w.WriteMsg(r)
		select {
		case responded <- struct{}{}:
		default:
		}
	})}
	go server.ActivateAndServe()
	t.Cleanup(func() { _ = server.Shutdown(); _ = conn.Close() })
	bs, err := New("example.test", 443, netip.MustParseAddrPort(conn.LocalAddr().String()), 4, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, _, err := bs.resolve(ctx, dns.TypeA)
		result <- err
	}()
	select {
	case <-responded:
	case <-ctx.Done():
		t.Fatal("server did not receive query")
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("resolve error = %v, want canceled", err)
	}
}
