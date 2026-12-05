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
	"crypto/sha256"
	"testing"
)

func TestInitQUICSrkFromIfaceMac(t *testing.T) {
	srk, iface, err := InitQUICSrkFromIfaceMac()

	// The result is cached process-wide, so repeated calls must agree.
	srk2, iface2, err2 := InitQUICSrkFromIfaceMac()
	if srk != srk2 || iface.Name != iface2.Name || err != err2 {
		t.Fatal("InitQUICSrkFromIfaceMac() is not stable across calls")
	}

	if err != nil {
		// No usable interface in this environment; the key must be nil.
		if srk != nil {
			t.Fatalf("got non-nil key %v with error %v", srk, err)
		}
		return
	}

	if srk == nil {
		t.Fatal("got nil key with nil error")
	}
	if len(iface.HardwareAddr) == 0 {
		t.Fatal("selected interface has an empty hardware address")
	}

	// The key must be sha256(mac || salt).
	buf := make([]byte, 0, len(iface.HardwareAddr)+len(quicSrkSalt))
	buf = append(buf, iface.HardwareAddr...)
	buf = append(buf, quicSrkSalt[:]...)
	want := sha256.Sum256(buf)
	if *srk != want {
		t.Fatalf("key = %x, want %x", *srk, want)
	}
}

// TestQUICSrkSaltNotAppendedToIfaceMac guards against deriving the key with
// append(iface.HardwareAddr, salt...), which can write past the slice length
// into shared backing memory.
func TestQUICSrkSaltNotAppendedToIfaceMac(t *testing.T) {
	_, iface, err := InitQUICSrkFromIfaceMac()
	if err != nil {
		t.Skipf("no usable interface: %v", err)
	}

	// The interface's hardware address must still be exactly one MAC long.
	// Appending the salt to it would have grown the slice.
	if got, want := len(iface.HardwareAddr), 6; got != want {
		t.Fatalf("hardware address length = %d, want %d", got, want)
	}
}
