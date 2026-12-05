//go:build linux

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
	"testing"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"
)

func TestControlMessages(t *testing.T) {
	for _, tc := range []struct {
		name  string
		parse func([]byte) (net.IP, error)
		ip    net.IP
	}{
		{"ipv4", getOOBFromCM4, net.ParseIP("192.0.2.1")},
		{"ipv6", getOOBFromCM6, net.ParseIP("2001:db8::1")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.parse(nil); !errors.Is(err, errCmNoDstAddr) {
				t.Fatalf("empty control message: %v", err)
			}
			if _, err := tc.parse([]byte{1, 2, 3}); err == nil {
				t.Fatal("expected malformed control message error")
			}
			wire := srcIP2Cm(tc.ip)
			if len(wire) == 0 {
				t.Fatal("empty control message")
			}
			// IPv6 packet info uses the same address field for sending and
			// receiving; IPv4 uses separate source and destination fields.
			if tc.name == "ipv6" {
				ip, err := tc.parse(wire)
				if err != nil || !ip.Equal(tc.ip) {
					t.Fatalf("destination: %v, %v", ip, err)
				}
				var cm ipv6.ControlMessage
				if err := cm.Parse(wire); err != nil || !cm.Dst.Equal(tc.ip) {
					t.Fatalf("control message: %v, %v", &cm, err)
				}
			} else {
				want := unix.PktInfo4(&unix.Inet4Pktinfo{Spec_dst: [4]byte{192, 0, 2, 1}})
				if string(wire) != string(want) {
					t.Fatalf("source control message: %x, want %x", wire, want)
				}
				incoming := unix.PktInfo4(&unix.Inet4Pktinfo{Addr: [4]byte{192, 0, 2, 1}})
				ip, err := tc.parse(incoming)
				if err != nil || !ip.Equal(tc.ip) {
					t.Fatalf("destination: %v, %v", ip, err)
				}
			}
		})
	}
	if got := srcIP2Cm(net.IP{1, 2, 3}); got != nil {
		t.Fatalf("invalid IP: %x", got)
	}
}

func TestUDPWildcardPreservesDestinationAddress(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	// Enable packet info before sending, so the first datagram cannot race
	// the server's socket initialization.
	if _, _, err := initOobHandler(server); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- ServeUDP(server, handlerFunc(func(_ context.Context, q *dns.Msg, _ QueryMeta) *dns.Msg {
			return reply(q)
		}), UDPServerOpts{})
	}()
	dst := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2), Port: server.LocalAddr().(*net.UDPAddr).Port}
	client, err := net.DialUDP("udp4", nil, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(testTimeout)); err != nil {
		t.Fatal(err)
	}
	wire, err := testQuery(10).Pack()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(wire); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, dns.MaxMsgSize)
	n, err := client.Read(buf)
	if err != nil {
		t.Fatalf("response from the expected address: %v", err)
	}
	var resp dns.Msg
	if err := resp.Unpack(buf[:n]); err != nil || resp.Id != 10 || !resp.Response {
		t.Fatalf("response: %v, %v", &resp, err)
	}
	server.Close()
	if err := receive(t, done); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("read error: %v", err)
	}
}

func TestInitOobHandlerClosedSocket(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, _, err := initOobHandler(c); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("error: %v", err)
	}
}
