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

import (
	"strings"
	"testing"
)

func TestSplitString2(t *testing.T) {
	tests := []struct {
		name   string
		s      string
		symbol string
		wantS1 string
		wantS2 string
		wantOk bool
	}{
		{name: "empty input and symbol", s: "", symbol: "", wantS1: "", wantS2: "", wantOk: true},
		{name: "empty symbol returns whole input", s: "///", symbol: "", wantS1: "", wantS2: "///", wantOk: true},
		{name: "split at start", s: "///", symbol: "/", wantS1: "", wantS2: "//", wantOk: true},
		{name: "split at end", s: "--/", symbol: "/", wantS1: "--", wantS2: "", wantOk: true},
		{name: "split url", s: "https://example.com", symbol: "://", wantS1: "https", wantS2: "example.com", wantOk: true},
		{name: "split url without scheme", s: "://example.com", symbol: "://", wantS1: "", wantS2: "example.com", wantOk: true},
		{name: "split url without host", s: "https://", symbol: "://", wantS1: "https", wantS2: "", wantOk: true},
		{name: "symbol not found", s: "--/", symbol: "*", wantS1: "", wantS2: "", wantOk: false},
		{name: "only first occurrence is split", s: "a://b://c", symbol: "://", wantS1: "a", wantS2: "b://c", wantOk: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotS1, gotS2, gotOk := SplitString2(tt.s, tt.symbol)
			if gotS1 != tt.wantS1 || gotS2 != tt.wantS2 || gotOk != tt.wantOk {
				t.Fatalf("SplitString2(%q, %q) = (%q, %q, %v), want (%q, %q, %v)",
					tt.s, tt.symbol, gotS1, gotS2, gotOk, tt.wantS1, tt.wantS2, tt.wantOk)
			}
		})
	}
}

func TestRemoveComment(t *testing.T) {
	tests := []struct {
		name   string
		s      string
		symbol string
		want   string
	}{
		{name: "empty input and symbol", s: "", symbol: "", want: ""},
		{name: "empty symbol truncates everything", s: "12345", symbol: "", want: ""},
		{name: "empty input", s: "", symbol: "#", want: ""},
		{name: "remove single char comment", s: "123/456", symbol: "/", want: "123"},
		{name: "remove multi char comment", s: "123//456", symbol: "//", want: "123"},
		{name: "symbol not found", s: "123/*/456", symbol: "//", want: "123/*/456"},
		{name: "comment at start", s: "#comment", symbol: "#", want: ""},
		{name: "only first occurrence is removed", s: "a#b#c", symbol: "#", want: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RemoveComment(tt.s, tt.symbol); got != tt.want {
				t.Fatalf("RemoveComment(%q, %q) = %q, want %q", tt.s, tt.symbol, got, tt.want)
			}
		})
	}
}

func TestBytesToStringUnsafe(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{name: "nil", in: nil, want: ""},
		{name: "empty", in: []byte{}, want: ""},
		{name: "ascii", in: []byte("hello"), want: "hello"},
		{name: "binary", in: []byte{0x00, 0xff, 0x10}, want: "\x00\xff\x10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BytesToStringUnsafe(tt.in); got != tt.want {
				t.Fatalf("BytesToStringUnsafe(%v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestBytesToStringUnsafeAliases documents that the conversion does not copy:
// mutating the source slice is visible through the returned string.
func TestBytesToStringUnsafeAliases(t *testing.T) {
	b := []byte("abc")
	s := BytesToStringUnsafe(b)
	b[0] = 'x'
	if !strings.HasPrefix(s, "x") {
		t.Fatalf("expected returned string to alias the source slice, got %q", s)
	}
}
