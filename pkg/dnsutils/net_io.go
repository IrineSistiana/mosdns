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

package dnsutils

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/miekg/dns"
)

const (
	DnsHeaderLen = 12 // minimum dns msg size
)

var (
	ErrPayloadTooSmall = errors.New("payload is to small for a valid dns msg")
)

// ReadRawMsgFromTCP reads msg from c in RFC 1035 format (msg is prefixed
// with a two byte length field).
// n represents how many bytes are read from c.
func ReadRawMsgFromTCP(c io.Reader) ([]byte, error) {
	var h [2]byte
	_, err := io.ReadFull(c, h[:])
	if err != nil {
		return nil, err
	}

	// dns length
	length := binary.BigEndian.Uint16(h[:])
	if length <= DnsHeaderLen {
		return nil, ErrPayloadTooSmall
	}

	b := make([]byte, length)
	_, err = io.ReadFull(c, b)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// ReadMsgFromTCP reads msg from c in RFC 1035 format (msg is prefixed
// with a two byte length field).
// n represents how many bytes are read from c.
func ReadMsgFromTCP(c io.Reader) (*dns.Msg, int, error) {
	b, err := ReadRawMsgFromTCP(c)
	if err != nil {
		return nil, 0, err
	}

	m, err := unpackMsgWithDetailedErr(b)
	return m, len(b) + 2, err
}

// PackTCPMsg packs m to wire format and prefixes it with a two byte length
// field, as required by RFC 1035 over stream transports.
func PackTCPMsg(m *dns.Msg) ([]byte, error) {
	wire, err := m.Pack()
	if err != nil {
		return nil, err
	}

	l := len(wire)
	if l > dns.MaxMsgSize {
		return nil, fmt.Errorf("dns payload size %d is too large", l)
	}

	b := make([]byte, 2+l)
	binary.BigEndian.PutUint16(b, uint16(l))
	copy(b[2:], wire)
	return b, nil
}

// WriteMsgToTCP packs and writes m to c in RFC 1035 format.
// n represents how many bytes are written to c.
func WriteMsgToTCP(c io.Writer, m *dns.Msg) (n int, err error) {
	buf, err := PackTCPMsg(m)
	if err != nil {
		return 0, err
	}
	return c.Write(buf)
}

// WriteRawMsgToTCP See WriteMsgToTCP
func WriteRawMsgToTCP(c io.Writer, b []byte) (n int, err error) {
	if len(b) > dns.MaxMsgSize {
		return 0, fmt.Errorf("payload length %d is greater than dns max msg size", len(b))
	}

	buf := make([]byte, 2+len(b))
	binary.BigEndian.PutUint16(buf[:2], uint16(len(b)))
	copy(buf[2:], b)
	return c.Write(buf)
}

func WriteMsgToUDP(c io.Writer, m *dns.Msg) (int, error) {
	b, err := m.Pack()
	if err != nil {
		return 0, err
	}
	return c.Write(b)
}

func ReadMsgFromUDP(c io.Reader, bufSize int) (*dns.Msg, int, error) {
	if bufSize < dns.MinMsgSize {
		bufSize = dns.MinMsgSize
	}

	b := make([]byte, bufSize)
	n, err := c.Read(b)
	if err != nil {
		return nil, n, err
	}

	m, err := unpackMsgWithDetailedErr(b[:n])
	return m, n, err
}

func unpackMsgWithDetailedErr(b []byte) (*dns.Msg, error) {
	m := new(dns.Msg)
	if err := m.Unpack(b); err != nil {
		return nil, fmt.Errorf("failed to unpack msg [%x], %w", b, err)
	}
	return m, nil
}
