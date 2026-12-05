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
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestServeUDP(t *testing.T) {
	for _, listen := range []string{"127.0.0.1:0", "0.0.0.0:0"} {
		t.Run(listen, func(t *testing.T) {
			serverAddr, err := net.ResolveUDPAddr("udp4", listen)
			if err != nil {
				t.Fatal(err)
			}
			server, err := net.ListenUDP("udp4", serverAddr)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			seen := make(chan handledQuery, 2)
			done := make(chan error, 1)
			go func() {
				done <- ServeUDP(server, handlerFunc(func(ctx context.Context, q *dns.Msg, meta QueryMeta) *dns.Msg {
					seen <- handledQuery{ctx, q, meta}
					if q.Id == 1 {
						return nil
					}
					return reply(q)
				}), UDPServerOpts{})
			}()
			dst := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: server.LocalAddr().(*net.UDPAddr).Port}
			client, err := net.DialUDP("udp4", nil, dst)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.SetDeadline(time.Now().Add(testTimeout)); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Write([]byte{1, 2}); err != nil {
				t.Fatal(err)
			}
			for _, id := range []uint16{1, 2} {
				wire, err := testQuery(id).Pack()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := client.Write(wire); err != nil {
					t.Fatal(err)
				}
			}
			first, second := receive(t, seen), receive(t, seen)
			for _, got := range []handledQuery{first, second} {
				if got.meta.ClientAddr != netip.MustParseAddr("127.0.0.1") || !got.meta.FromUDP || got.meta.ServerName != "" || got.meta.UrlPath != "" {
					t.Fatalf("metadata: %+v", got.meta)
				}
			}
			if first.q.Id+second.q.Id != 3 {
				t.Fatalf("unexpected query IDs: %d, %d", first.q.Id, second.q.Id)
			}
			buf := make([]byte, dns.MaxMsgSize)
			n, err := client.Read(buf)
			if err != nil {
				t.Fatal(err)
			}
			var resp dns.Msg
			if err := resp.Unpack(buf[:n]); err != nil || !resp.Response || resp.Id != 2 {
				t.Fatalf("response: %v, %v", &resp, err)
			}
			server.Close()
			if err := receive(t, done); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("read error: %v", err)
			}
			receive(t, first.ctx.Done())
			if !errors.Is(context.Cause(first.ctx), errListenerCtxCanceled) {
				t.Fatalf("context cause: %v", context.Cause(first.ctx))
			}
		})
	}
}
