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
	"fmt"
	"net/netip"

	"go4.org/netipx"
)

// List is a list of netip.Prefix. It stores all netip.Prefix in one single slice
// and use binary search.
// It is suitable for large static cidr search.
type List struct {
	// stores valid and masked netip.Prefix(s)
	e      []netip.Prefix
	sorted bool
}

// NewList returns a *List.
func NewList() *List {
	return &List{
		e: make([]netip.Prefix, 0),
	}
}

func mustValid(l []netip.Prefix) {
	for i, prefix := range l {
		if !prefix.IsValid() {
			panic(fmt.Sprintf("invalid prefix at #%d", i))
		}
	}
}

// Append appends new netip.Prefix(s) to the list.
// This modified the list. Caller must call List.Sort() before calling List.Contains()
//
// Append panics if any prefix is invalid. IPv4 prefixes are converted to their
// 4-in-6 form so that the whole list can be sorted and searched uniformly.
// The given slice is not modified.
func (list *List) Append(newNet ...netip.Prefix) {
	if len(newNet) == 0 {
		return
	}
	mustValid(newNet)
	for _, n := range newNet {
		addr := n.Addr()
		bits := n.Bits()
		if addr.Is4() {
			addr = to6(addr)
			bits += 96
		}
		list.e = append(list.e, netip.PrefixFrom(addr, bits).Masked())
	}
	list.sorted = false
}

// Sort sorts and compacts the list. It must be called after the list is
// modified and before calling List.Contains().
//
// The list is reduced to the minimal, sorted set of prefixes that covers the
// same addresses: overlapping prefixes are subsumed and adjacent prefixes are
// merged. For example, 10.0.0.0/24 and 10.0.1.0/24 are merged into 10.0.0.0/23.
// Sorting an already sorted list is a no-op.
func (list *List) Sort() {
	if list.sorted {
		return
	}

	builder := new(netipx.IPSetBuilder)
	for _, p := range list.e {
		builder.AddPrefix(p)
	}
	set, err := builder.IPSet()
	if err != nil {
		// Append rejects invalid prefixes, so list.e only holds valid ones.
		panic(fmt.Sprintf("netlist: invalid prefix in list: %v", err))
	}
	list.e = set.Prefixes()
	list.sorted = true
}

// Len returns the number of prefixes in the list. After Sort, it is the number
// of prefixes in the merged set, which may be smaller than the number of
// appended prefixes.
func (list *List) Len() int {
	return len(list.e)
}

// Less reports whether the prefix at index i sorts before the one at index j.
//
// Sort no longer uses Less/Swap (it delegates compaction to netipx), and Less
// only orders by address, so it does not describe the order of a sorted list.
// The method is kept for API compatibility only.
func (list *List) Less(i, j int) bool {
	return list.e[i].Addr().Less(list.e[j].Addr())
}

// Swap swaps the prefixes at index i and j.
//
// Sort no longer uses Less/Swap. The method is kept for API compatibility only.
func (list *List) Swap(i, j int) {
	list.e[i], list.e[j] = list.e[j], list.e[i]
}

func (list *List) Match(addr netip.Addr) bool {
	return list.Contains(addr)
}

// Contains reports whether the list includes the given netip.Addr.
func (list *List) Contains(addr netip.Addr) bool {
	if !list.sorted {
		panic("list is not sorted")
	}
	if !addr.IsValid() {
		return false
	}

	addr = to6(addr)

	i, j := 0, len(list.e)
	for i < j {
		h := int(uint(i+j) >> 1) // avoid overflow when computing h
		if list.e[h].Addr().Compare(addr) <= 0 {
			i = h + 1
		} else {
			j = h
		}
	}

	if i == 0 {
		return false
	}

	return list.e[i-1].Contains(addr)
}

func to6(addr netip.Addr) netip.Addr {
	if addr.Is6() {
		return addr
	}
	return netip.AddrFrom16(addr.As16())
}
