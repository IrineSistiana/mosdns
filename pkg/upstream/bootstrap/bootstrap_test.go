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
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
	"go.uber.org/zap"
)

func TestResolveIgnoresUnmatchedResponses(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*dns.Msg)
	}{
		{"id", func(m *dns.Msg) { m.Id++ }},
		{"query flag", func(m *dns.Msg) { m.Response = false }},
		{"opcode", func(m *dns.Msg) { m.Opcode = dns.OpcodeStatus }},
		{"missing question", func(m *dns.Msg) { m.Question = nil }},
		{"extra question", func(m *dns.Msg) { m.Question = append(m.Question, m.Question[0]) }},
		{"name", func(m *dns.Msg) { m.Question[0].Name = "other.test." }},
		{"type", func(m *dns.Msg) { m.Question[0].Qtype = dns.TypeAAAA }},
		{"class", func(m *dns.Msg) { m.Question[0].Qclass = dns.ClassCHAOS }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pc, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pc.Close() })

			serverErr := make(chan error, 1)
			go func() {
				buf := make([]byte, dns.MaxMsgSize)
				n, addr, err := pc.ReadFrom(buf)
				if err != nil {
					serverErr <- err
					return
				}
				q := new(dns.Msg)
				if err := q.Unpack(buf[:n]); err != nil {
					serverErr <- err
					return
				}

				bad := new(dns.Msg)
				bad.SetReply(q)
				tt.change(bad)
				bad.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 1},
					A:   net.IPv4(192, 0, 2, 99),
				}}
				b, err := bad.Pack()
				if err != nil {
					serverErr <- err
					return
				}
				if _, err := pc.WriteTo(b, addr); err != nil {
					serverErr <- err
					return
				}

				good := new(dns.Msg)
				good.SetReply(q)
				good.Question[0].Name = strings.ToUpper(good.Question[0].Name)
				good.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 42},
					A:   net.IPv4(192, 0, 2, 1),
				}}
				b, err = good.Pack()
				if err != nil {
					serverErr <- err
					return
				}
				if _, err := pc.WriteTo(b, addr); err != nil {
					serverErr <- err
					return
				}
				serverErr <- nil
			}()

			bs, err := New("example.test", 443, netip.MustParseAddrPort(pc.LocalAddr().String()), 4, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			addr, ttl, err := bs.resolve(ctx, dns.TypeA)
			if err != nil {
				t.Fatalf("resolve error: %v", err)
			}
			if err := <-serverErr; err != nil {
				t.Fatalf("server error: %v", err)
			}
			if addr != netip.MustParseAddr("192.0.2.1") || ttl != 42 {
				t.Fatalf("resolve = %v, %d, want 192.0.2.1, 42", addr, ttl)
			}
		})
	}
}
