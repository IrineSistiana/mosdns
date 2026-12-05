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

package upstream

import (
	"net/netip"
	"testing"
)

func TestParseDialAddr(t *testing.T) {
	tests := []struct {
		name, urlHost, dialAddr, host string
		defaultPort, port             uint16
		wantErr                       bool
	}{
		{name: "default port", urlHost: "192.0.2.1", defaultPort: 53, host: "192.0.2.1", port: 53},
		{name: "explicit port", urlHost: "example.com:5353", defaultPort: 53, host: "example.com", port: 5353},
		{name: "override", urlHost: "example.com:443", dialAddr: "192.0.2.1:8443", defaultPort: 443, host: "192.0.2.1", port: 8443},
		{name: "ipv6", urlHost: "2001:db8::1", defaultPort: 53, host: "2001:db8::1", port: 53},
		{name: "bracketed ipv6 override", urlHost: "example.com", dialAddr: "[2001:db8::1]", defaultPort: 53, host: "2001:db8::1", port: 53},
		{name: "ipv6 port", urlHost: "[2001:db8::1]:5353", defaultPort: 53, host: "2001:db8::1", port: 5353},
		{name: "zero port", urlHost: "example.com:0", defaultPort: 53, host: "example.com", port: 53},
		{name: "invalid port", urlHost: "example.com:65536", defaultPort: 53, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, port, err := parseDialAddr(tt.urlHost, tt.dialAddr, tt.defaultPort)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseDialAddr() error = %v, want error %v", err, tt.wantErr)
			}
			if !tt.wantErr && (host != tt.host || port != tt.port) {
				t.Errorf("parseDialAddr() = %q, %d; want %q, %d", host, port, tt.host, tt.port)
			}
		})
	}
}

func TestParseBootstrapAp(t *testing.T) {
	tests := []struct {
		input, want string
		wantErr     bool
	}{
		{input: "192.0.2.1", want: "192.0.2.1:53"},
		{input: "192.0.2.1:5353", want: "192.0.2.1:5353"},
		{input: "2001:db8::1", want: "[2001:db8::1]:53"},
		{input: "[2001:db8::1]", want: "[2001:db8::1]:53"},
		{input: "[2001:db8::1]:5353", want: "[2001:db8::1]:5353"},
		{input: "example.com", wantErr: true},
		{input: "192.0.2.1:65536", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := parseBootstrapAp(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseBootstrapAp() error = %v, want error %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != netip.MustParseAddrPort(tt.want) {
				t.Errorf("parseBootstrapAp() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNewUpstreamBracketedIPv6(t *testing.T) {
	for _, addr := range []string{"[::1]", "udp://[2001:db8::1]", "tcp://[::1]"} {
		t.Run(addr, func(t *testing.T) {
			u, err := NewUpstream(addr, Opt{})
			if err != nil {
				t.Fatal(err)
			}
			if err := u.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTryTrimIPv6Brackets(t *testing.T) {
	for _, tt := range []struct{ input, want string }{
		{"[::1]", "::1"},
		{"[2001:db8::1]", "2001:db8::1"},
		{"[::1]:53", "[::1]:53"},
		{"::1", "::1"},
		{"", ""},
	} {
		t.Run(tt.input, func(t *testing.T) {
			if got := tryTrimIpv6Brackets(tt.input); got != tt.want {
				t.Errorf("tryTrimIpv6Brackets(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
