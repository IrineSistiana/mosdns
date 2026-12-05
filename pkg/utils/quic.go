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
	"errors"
	"net"
	"sync"
)

// quicSrkSalt is mixed into the interface MAC before hashing so that the
// derived key is specific to mosdns rather than a plain hash of the MAC.
var quicSrkSalt = [32]byte{115, 189, 156, 229, 145, 216, 251, 127, 220, 89,
	243, 234, 211, 79, 190, 166, 135, 253, 183, 36, 245, 174, 78, 200, 54, 213,
	85, 255, 104, 240, 103, 27}

var (
	quicSrkInitOnce  sync.Once
	quicSrk          *[32]byte
	quicSrkFromIface net.Interface
	quicSrkInitErr   error
)

func initQUICSrkFromIfaceMac() {
	nonZero := func(b []byte) bool {
		for _, i := range b {
			if i != 0 {
				return true
			}
		}
		return false
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		quicSrkInitErr = err
		return
	}
	for _, iface := range ifaces {
		if !nonZero(iface.HardwareAddr) {
			continue
		}
		// Hash a fresh buffer instead of appending to iface.HardwareAddr, so
		// the result never depends on the slice's spare capacity.
		buf := make([]byte, 0, len(iface.HardwareAddr)+len(quicSrkSalt))
		buf = append(buf, iface.HardwareAddr...)
		buf = append(buf, quicSrkSalt[:]...)
		k := sha256.Sum256(buf)
		quicSrk = &k
		quicSrkFromIface = iface
		return
	}
	quicSrkInitErr = errors.New("cannot find non-zero mac interface")
}

// InitQUICSrkFromIfaceMac derives a QUIC stateless reset key from the MAC
// address of the first interface that has a non-zero hardware address, mixed
// with a fixed salt and hashed with SHA-256.
//
// The key is computed once per process; subsequent calls return the same
// values. If no suitable interface exists, it returns a nil key and a non-nil
// error, and callers should disable stateless resets.
func InitQUICSrkFromIfaceMac() (*[32]byte, net.Interface, error) {
	quicSrkInitOnce.Do(initQUICSrkFromIfaceMac)
	return quicSrk, quicSrkFromIface, quicSrkInitErr
}
