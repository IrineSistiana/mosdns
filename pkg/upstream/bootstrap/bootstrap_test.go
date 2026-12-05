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
