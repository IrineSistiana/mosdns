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

package utils

import "testing"

func TestSplitSchemeAndHost(t *testing.T) {
	tests := []struct {
		name       string
		addr       string
		wantScheme string
		wantHost   string
	}{
		{name: "empty", addr: "", wantScheme: "", wantHost: ""},
		{name: "no scheme", addr: "example.com:53", wantScheme: "", wantHost: "example.com:53"},
		{name: "tcp", addr: "tcp://1.1.1.1:53", wantScheme: "tcp", wantHost: "1.1.1.1:53"},
		{name: "tls", addr: "tls://dns.example.com:853", wantScheme: "tls", wantHost: "dns.example.com:853"},
		{name: "scheme only", addr: "https://", wantScheme: "https", wantHost: ""},
		{name: "host only", addr: "://example.com", wantScheme: "", wantHost: "example.com"},
		{name: "only first separator splits", addr: "a://b://c", wantScheme: "a", wantHost: "b://c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotScheme, gotHost := SplitSchemeAndHost(tt.addr)
			if gotScheme != tt.wantScheme || gotHost != tt.wantHost {
				t.Fatalf("SplitSchemeAndHost(%q) = (%q, %q), want (%q, %q)",
					tt.addr, gotScheme, gotHost, tt.wantScheme, tt.wantHost)
			}
		})
	}
}
