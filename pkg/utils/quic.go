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
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
)

// QUICSrkSecretEnv is the environment variable that can be used to supply a
// QUIC stateless reset key. Its value must be 32 bytes encoded as hex (64
// characters) or base64 (standard or URL-safe, with or without padding).
//
// When set, the key is used as-is and the interface MAC fallback is skipped.
// This lets operators keep the key secret and stable across restarts, which
// the MAC-derived key cannot provide.
const QUICSrkSecretEnv = "MOSDNS_QUIC_SRK_SECRET"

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

// parseQUICSrkSecret decodes a 32-byte key from s. It accepts hex and base64
// (standard or URL-safe, padded or unpadded) encodings.
func parseQUICSrkSecret(s string) (*[32]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("secret is empty")
	}

	var b []byte
	var err error
	switch len(s) {
	case 64:
		// 32 bytes as hex. Fall through to base64 if it is not valid hex.
		if b, err = hex.DecodeString(s); err != nil {
			b, err = decodeBase64(s)
		}
	default:
		b, err = decodeBase64(s)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot decode secret: %w", err)
	}
	if len(b) != 32 {
		return nil, fmt.Errorf("secret must be 32 bytes, got %d", len(b))
	}

	var k [32]byte
	copy(k[:], b)
	return &k, nil
}

func decodeBase64(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("not valid hex or base64")
}

func initQUICSrk() {
	if s := os.Getenv(QUICSrkSecretEnv); s != "" {
		k, err := parseQUICSrkSecret(s)
		if err != nil {
			quicSrkInitErr = fmt.Errorf("invalid %s: %w", QUICSrkSecretEnv, err)
			return
		}
		quicSrk = k
		return
	}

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

// InitQUICSrk returns the QUIC stateless reset key.
//
// If the MOSDNS_QUIC_SRK_SECRET environment variable is set, the key is decoded
// from it (32 bytes as hex or base64) and iface is the zero value. Otherwise
// the key is derived from the MAC address of the first interface that has a
// non-zero hardware address, mixed with a fixed salt and hashed with SHA-256,
// and iface is that interface.
//
// The key is computed once per process; subsequent calls return the same
// values. On error the returned key is nil and callers should disable
// stateless resets.
func InitQUICSrk() (*[32]byte, net.Interface, error) {
	quicSrkInitOnce.Do(initQUICSrk)
	return quicSrk, quicSrkFromIface, quicSrkInitErr
}
