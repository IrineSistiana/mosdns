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

package netlist

import (
	"bytes"
	"net/netip"
	"testing"

	"go4.org/netipx"
)

// TestList_Append_DoesNotModifyInput guards against Append rewriting the
// caller's variadic slice with 4-in-6 converted prefixes.
func TestList_Append_DoesNotModifyInput(t *testing.T) {
	in := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("2001:db8::/32"),
	}
	want := append([]netip.Prefix(nil), in...)

	l := NewList()
	l.Append(in...)

	for i := range want {
		if in[i] != want[i] {
			t.Fatalf("input slice modified at #%d: got %v, want %v", i, in[i], want[i])
		}
	}
}

func TestList_Append_Empty(t *testing.T) {
	l := NewList()
	l.Append()
	l.Sort()
	if l.Len() != 0 {
		t.Fatalf("Len() = %d, want 0", l.Len())
	}
	if l.Contains(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("empty list should not contain anything")
	}
}

func TestList_Append_InvalidPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Append() with an invalid prefix should panic")
		}
	}()
	l := NewList()
	l.Append(netip.Prefix{})
}

// TestList_Append_InvalidDoesNotCorrupt verifies that a panicking Append does
// not leave a partially converted or appended prefix behind.
func TestList_Append_InvalidDoesNotCorrupt(t *testing.T) {
	l := NewList()
	l.Append(netip.MustParsePrefix("10.0.0.0/8"))
	l.Sort()

	func() {
		defer func() { _ = recover() }()
		l.Append(
			netip.MustParsePrefix("192.168.0.0/16"),
			netip.Prefix{}, // invalid, must reject the whole batch
		)
	}()

	l.Sort()
	if l.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", l.Len())
	}
	if l.Contains(netip.MustParseAddr("192.168.0.1")) {
		t.Fatal("invalid batch should not have been appended")
	}
}

func TestList_Sort_Idempotent(t *testing.T) {
	l := NewList()
	l.Append(
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("10.0.0.0/8"),
	)
	l.Sort()
	first := append([]netip.Prefix(nil), l.e...)
	l.Sort()
	if len(l.e) != len(first) {
		t.Fatalf("Sort() changed length: %d -> %d", len(first), len(l.e))
	}
	for i := range first {
		if l.e[i] != first[i] {
			t.Fatalf("Sort() changed element #%d: %v -> %v", i, first[i], l.e[i])
		}
	}
}

// TestList_Contains_IPv4AndIPv6 covers 4-in-6 conversion for both the stored
// prefixes and the searched addresses.
func TestList_Contains_IPv4AndIPv6(t *testing.T) {
	l := NewList()
	l.Append(
		netip.MustParsePrefix("192.168.1.0/24"),
		netip.MustParsePrefix("2001:db8::/32"),
	)
	l.Sort()

	tests := []struct {
		addr string
		want bool
	}{
		{"192.168.1.1", true},
		{"192.168.1.255", true},
		{"192.168.2.1", false},
		{"::ffff:192.168.1.1", true}, // 4-in-6 form of a matching IPv4
		{"2001:db8::1", true},
		{"2001:db9::1", false},
	}
	for _, tt := range tests {
		if got := l.Contains(netip.MustParseAddr(tt.addr)); got != tt.want {
			t.Errorf("Contains(%s) = %v, want %v", tt.addr, got, tt.want)
		}
	}
}

func TestList_Contains_InvalidAddr(t *testing.T) {
	l := NewList()
	l.Append(netip.MustParsePrefix("0.0.0.0/0"))
	l.Sort()
	if l.Contains(netip.Addr{}) {
		t.Fatal("Contains() with an invalid address should be false")
	}
}

func TestList_Contains_UnsortedPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Contains() on an unsorted list should panic")
		}
	}()
	l := NewList()
	l.Append(netip.MustParsePrefix("10.0.0.0/8"))
	l.Contains(netip.MustParseAddr("10.0.0.1"))
}

// TestList_Sort_MergeSemantics documents the merge rules of Sort().
func TestList_Sort_MergeSemantics(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "subnet subsumed by shorter prefix",
			in:   []string{"10.0.0.0/8", "10.1.0.0/16"},
			want: []string{"10.0.0.0/8"},
		},
		{
			name: "same addr keeps shorter prefix",
			in:   []string{"10.0.0.0/16", "10.0.0.0/8"},
			want: []string{"10.0.0.0/8"},
		},
		{
			name: "duplicates collapse",
			in:   []string{"10.0.0.0/8", "10.0.0.0/8"},
			want: []string{"10.0.0.0/8"},
		},
		{
			name: "disjoint kept",
			in:   []string{"10.0.0.0/8", "12.0.0.0/8"},
			want: []string{"10.0.0.0/8", "12.0.0.0/8"},
		},
		{
			// Adjacent aligned prefixes cover a contiguous range, so they are
			// merged into their common parent.
			name: "adjacent aligned prefixes merge",
			in:   []string{"10.0.0.0/8", "11.0.0.0/8"},
			want: []string{"10.0.0.0/7"},
		},
		{
			name: "adjacent siblings merge into parent",
			in:   []string{"10.0.0.0/24", "10.0.1.0/24"},
			want: []string{"10.0.0.0/23"},
		},
		{
			name: "overlapping siblings merge",
			in:   []string{"10.0.0.0/23", "10.0.1.0/24"},
			want: []string{"10.0.0.0/23"},
		},
		{
			// A run of addresses that is not prefix aligned is covered by the
			// minimal set of prefixes.
			name: "unaligned range splits into prefixes",
			in:   []string{"10.0.0.0/24", "10.0.1.0/24", "10.0.2.0/24"},
			want: []string{"10.0.0.0/23", "10.0.2.0/24"},
		},
		{
			name: "full ipv4 space collapses",
			in:   []string{"0.0.0.0/1", "128.0.0.0/1"},
			want: []string{"0.0.0.0/0"},
		},
		{
			name: "ipv6 adjacent merge",
			in:   []string{"2001:db8::/33", "2001:db8:8000::/33"},
			want: []string{"2001:db8::/32"},
		},
		{
			name: "ipv4 and ipv6 stay separate",
			in:   []string{"10.0.0.0/8", "2001:db8::/32"},
			want: []string{"10.0.0.0/8", "2001:db8::/32"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := NewList()
			for _, s := range tt.in {
				l.Append(netip.MustParsePrefix(s))
			}
			l.Sort()

			if l.Len() != len(tt.want) {
				t.Fatalf("Len() = %d, want %d (got %v)", l.Len(), len(tt.want), l.e)
			}
			// The merged prefixes are sorted and must be exactly the expected
			// minimal set, compared in 4-in-6 normalized form.
			for i, s := range tt.want {
				want := netip.MustParsePrefix(s)
				if want.Addr().Is4() {
					want = netip.PrefixFrom(to6(want.Addr()), want.Bits()+96)
				}
				if l.e[i] != want {
					t.Errorf("prefix #%d = %v, want %v (got %v)", i, l.e[i], want, l.e)
				}
			}
		})
	}
}

// TestList_Sort_PreservesMembership checks that compaction never changes which
// addresses are contained in the list.
func TestList_Sort_PreservesMembership(t *testing.T) {
	var prefixes []netip.Prefix
	for _, s := range []string{
		"10.0.0.0/24", "10.0.1.0/24", "10.0.2.0/24", "10.0.4.0/23",
		"10.0.8.0/22", "10.1.0.0/16", "192.168.1.0/24", "192.168.2.0/24",
		"2001:db8::/33", "2001:db8:8000::/33", "2001:db8:1::/48",
	} {
		prefixes = append(prefixes, netip.MustParsePrefix(s))
	}

	l := NewList()
	l.Append(prefixes...)
	l.Sort()

	for _, p := range prefixes {
		// The network address and the last address of every original prefix
		// must still be matched.
		for _, addr := range []netip.Addr{p.Addr(), netipx.PrefixLastIP(p)} {
			if !l.Contains(addr) {
				t.Errorf("Contains(%s) = false after Sort, prefix %s lost", addr, p)
			}
		}
	}

	// Spot check addresses that were never covered.
	for _, s := range []string{"10.0.3.0", "10.0.16.0", "192.168.0.1", "2001:db9::"} {
		if l.Contains(netip.MustParseAddr(s)) {
			t.Errorf("Contains(%s) = true, address was never added", s)
		}
	}

	// The compacted set must not be larger than the input.
	if l.Len() > len(prefixes) {
		t.Errorf("Len() = %d, want <= %d", l.Len(), len(prefixes))
	}
}

// TestLoadFromReader covers comment/junk handling in the line based loader.
func TestLoadFromReader(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{
			name: "comments and blank lines",
			raw:  "# comment\n\n  \n10.0.0.0/8\n",
			want: []string{"10.0.0.0/8"},
		},
		{
			name: "trailing comment with space",
			raw:  "10.0.0.0/8 # comment\n",
			want: []string{"10.0.0.0/8"},
		},
		{
			name: "trailing comment with tab",
			raw:  "10.0.0.0/8\t# comment\n",
			want: []string{"10.0.0.0/8"},
		},
		{
			name: "trailing junk separated by tab",
			raw:  "10.0.0.0/8\t192.168.0.0/16\n",
			want: []string{"10.0.0.0/8"},
		},
		{
			name: "single address",
			raw:  "1.1.1.1\n",
			want: []string{"1.1.1.1/32"},
		},
		{
			name: "single ipv6 address",
			raw:  "2001:db8::1\n",
			want: []string{"2001:db8::1/128"},
		},
		{
			name:    "invalid line reports line number",
			raw:     "10.0.0.0/8\nnot-an-ip\n",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := NewList()
			err := LoadFromReader(l, bytes.NewBufferString(tt.raw))
			if (err != nil) != tt.wantErr {
				t.Fatalf("LoadFromReader() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			l.Sort()
			if l.Len() != len(tt.want) {
				t.Fatalf("Len() = %d, want %d (%v)", l.Len(), len(tt.want), l.e)
			}
			for _, s := range tt.want {
				if !l.Contains(netip.MustParsePrefix(s).Addr()) {
					t.Errorf("missing %s in %v", s, l.e)
				}
			}
		})
	}
}

func TestLoadFromText(t *testing.T) {
	tests := []struct {
		in      string
		wantErr bool
	}{
		{"10.0.0.0/8", false},
		{"10.0.0.1", false},
		{"2001:db8::/32", false},
		{"2001:db8::1", false},
		{"10.0.0.0/33", true},
		{"not-an-ip", true},
		{"", true},
	}
	for _, tt := range tests {
		l := NewList()
		err := LoadFromText(l, tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("LoadFromText(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			continue
		}
		if err == nil && l.Len() != 1 {
			t.Errorf("LoadFromText(%q): Len() = %d, want 1", tt.in, l.Len())
		}
	}
}
