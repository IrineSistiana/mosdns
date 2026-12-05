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
	"net"
	"strings"
	"sync"
	"testing"
)

func TestParseQUICSrkSecret(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	var want [32]byte
	copy(want[:], raw)

	tests := []struct {
		name    string
		in      string
		want    *[32]byte
		wantErr bool
	}{
		{name: "hex", in: hex.EncodeToString(raw), want: &want},
		{name: "hex uppercase", in: strings.ToUpper(hex.EncodeToString(raw)), want: &want},
		{name: "hex with surrounding space", in: "  " + hex.EncodeToString(raw) + "\n", want: &want},
		{name: "base64 std", in: base64.StdEncoding.EncodeToString(raw), want: &want},
		{name: "base64 raw std", in: base64.RawStdEncoding.EncodeToString(raw), want: &want},
		{name: "base64 url", in: base64.URLEncoding.EncodeToString(raw), want: &want},
		{name: "base64 raw url", in: base64.RawURLEncoding.EncodeToString(raw), want: &want},
		{name: "empty", in: "", wantErr: true},
		{name: "whitespace only", in: "   ", wantErr: true},
		{name: "too short", in: "abcd", wantErr: true},
		{name: "wrong length hex", in: hex.EncodeToString(raw[:16]), wantErr: true},
		{name: "wrong length base64", in: base64.StdEncoding.EncodeToString(raw[:16]), wantErr: true},
		{name: "not hex or base64", in: strings.Repeat("!", 64), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseQUICSrkSecret(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseQUICSrkSecret(%q) error = nil, want an error", tt.in)
				}
				if got != nil {
					t.Fatalf("parseQUICSrkSecret(%q) = %v, want nil on error", tt.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseQUICSrkSecret(%q) error = %v", tt.in, err)
			}
			if got == nil || *got != *tt.want {
				t.Fatalf("parseQUICSrkSecret(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// TestInitQUICSrkFromEnv verifies that the environment variable takes
// precedence over the interface MAC fallback. It mutates the package-level
// cache, so it must not run in parallel.
func TestInitQUICSrkFromEnv(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(0xff - i)
	}
	var want [32]byte
	copy(want[:], raw)

	// Reset the process-wide cache for this test.
	quicSrkInitOnce = sync.Once{}
	quicSrk = nil
	quicSrkFromIface = net.Interface{}
	quicSrkInitErr = nil
	t.Cleanup(func() {
		quicSrkInitOnce = sync.Once{}
		quicSrk = nil
		quicSrkFromIface = net.Interface{}
		quicSrkInitErr = nil
	})

	t.Setenv(QUICSrkSecretEnv, hex.EncodeToString(raw))

	srk, iface, err := InitQUICSrk()
	if err != nil {
		t.Fatalf("InitQUICSrk() error = %v", err)
	}
	if srk == nil || *srk != want {
		t.Fatalf("InitQUICSrk() key = %v, want %v", srk, want)
	}
	if iface.Name != "" {
		t.Fatalf("InitQUICSrk() iface = %q, want zero value when the env var is set", iface.Name)
	}
}

// TestInitQUICSrkInvalidEnv verifies that a malformed secret is reported
// instead of silently falling back to the MAC-derived key.
func TestInitQUICSrkInvalidEnv(t *testing.T) {
	quicSrkInitOnce = sync.Once{}
	quicSrk = nil
	quicSrkFromIface = net.Interface{}
	quicSrkInitErr = nil
	t.Cleanup(func() {
		quicSrkInitOnce = sync.Once{}
		quicSrk = nil
		quicSrkFromIface = net.Interface{}
		quicSrkInitErr = nil
	})

	t.Setenv(QUICSrkSecretEnv, "too-short")

	srk, _, err := InitQUICSrk()
	if err == nil {
		t.Fatal("InitQUICSrk() error = nil, want an error for an invalid secret")
	}
	if srk != nil {
		t.Fatalf("InitQUICSrk() key = %v, want nil on error", srk)
	}
}

func TestInitQUICSrkFromIfaceMac(t *testing.T) {
	quicSrkInitOnce = sync.Once{}
	quicSrk = nil
	quicSrkFromIface = net.Interface{}
	quicSrkInitErr = nil
	t.Cleanup(func() {
		quicSrkInitOnce = sync.Once{}
		quicSrk = nil
		quicSrkFromIface = net.Interface{}
		quicSrkInitErr = nil
	})

	// Make sure the env var does not interfere with the MAC fallback.
	t.Setenv(QUICSrkSecretEnv, "")

	srk, iface, err := InitQUICSrk()

	// The result is cached process-wide, so repeated calls must agree.
	srk2, iface2, err2 := InitQUICSrk()
	if srk != srk2 || iface.Name != iface2.Name || err != err2 {
		t.Fatal("InitQUICSrk() is not stable across calls")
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
	quicSrkInitOnce = sync.Once{}
	quicSrk = nil
	quicSrkFromIface = net.Interface{}
	quicSrkInitErr = nil
	t.Cleanup(func() {
		quicSrkInitOnce = sync.Once{}
		quicSrk = nil
		quicSrkFromIface = net.Interface{}
		quicSrkInitErr = nil
	})
	t.Setenv(QUICSrkSecretEnv, "")

	_, iface, err := InitQUICSrk()
	if err != nil {
		t.Skipf("no usable interface: %v", err)
	}

	// The interface's hardware address must still be exactly one MAC long.
	// Appending the salt to it would have grown the slice.
	if got, want := len(iface.HardwareAddr), 6; got != want {
		t.Fatalf("hardware address length = %d, want %d", got, want)
	}
}
