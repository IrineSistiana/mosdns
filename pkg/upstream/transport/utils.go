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

package transport

import (
	"encoding/binary"
	"io"
	"sync"

	"github.com/miekg/dns"
	"go.uber.org/zap"
	"golang.org/x/exp/constraints"
)

const (
	dnsHeaderLen = 12 // minimum dns msg size
)

// writeBufPool recycles the short-lived buffers used to frame outgoing
// queries. Unlike the buffers returned by the read helpers, these never
// escape this package, so their lifetime is fully bounded and they can be
// reused without exposing any release bookkeeping in the public API.
var writeBufPool = sync.Pool{
	New: func() any { return new([]byte) },
}

// maxPooledWriteBufCap caps the capacity of buffers kept in writeBufPool, so a
// single large query cannot pin a big allocation in the pool forever.
const maxPooledWriteBufCap = 8191

// getWriteBuf returns a pooled buffer of length n. The caller must pass the
// same pointer to putWriteBuf once the buffer has been written to the network.
func getWriteBuf(n int) *[]byte {
	bp := writeBufPool.Get().(*[]byte)
	if cap(*bp) < n {
		*bp = make([]byte, n)
	} else {
		*bp = (*bp)[:n]
	}
	return bp
}

func putWriteBuf(bp *[]byte) {
	if cap(*bp) > maxPooledWriteBufCap {
		return
	}
	writeBufPool.Put(bp)
}

func copyMsgWithLenHdr(m []byte) (*[]byte, error) {
	l := len(m)
	if l > dns.MaxMsgSize {
		return nil, ErrPayloadOverFlow
	}
	bp := getWriteBuf(l + 2)
	b := *bp
	binary.BigEndian.PutUint16(b, uint16(l))
	copy(b[2:], m)
	return bp, nil
}

func copyMsg(m []byte) *[]byte {
	bp := getWriteBuf(len(m))
	copy(*bp, m)
	return bp
}

// readMsgUdp reads dns frame from r. r typically should be a udp connection.
// It uses a 4kb rx buffer and ignores any payload that is too small for a dns msg.
// If no error, the length of payload always >= 12 bytes.
//
// The returned buffer escapes to the caller and is therefore allocated on the
// heap. It cannot be recycled without forcing every caller to track and
// release it again.
func readMsgUdp(r io.Reader) ([]byte, error) {
	// TODO: Make this configurable?
	// 4kb should be enough.
	payload := make([]byte, 4095)

readAgain:
	n, err := r.Read(payload)
	if err != nil {
		return nil, err
	}
	if n < dnsHeaderLen {
		goto readAgain
	}
	return payload[:n], nil
}

func setDefaultGZ[T constraints.Float | constraints.Integer](i *T, s, d T) {
	if s > 0 {
		*i = s
	} else {
		*i = d
	}
}

var nopLogger = zap.NewNop()

func setNonNilLogger(i **zap.Logger, s *zap.Logger) {
	if s != nil {
		*i = s
	} else {
		*i = nopLogger
	}
}
