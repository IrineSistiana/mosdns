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
	"errors"
	"testing"
)

type partialBodyReader struct {
	headerDone bool
	maxRead    int
	err        error
}

func (r *partialBodyReader) Read(p []byte) (int, error) {
	if !r.headerDone {
		r.headerDone = true
		p[0] = 0xff
		p[1] = 0xff
		return 2, nil
	}
	if len(p) > r.maxRead {
		r.maxRead = len(p)
	}
	return 0, r.err
}

func TestReadMsgFromTCPPartialBodyDoesNotAllocateFullBody(t *testing.T) {
	const maxChunk = 4096
	r := &partialBodyReader{err: errors.New("body stalled")}
	_, _, err := ReadMsgFromTCP(r)
	if !errors.Is(err, r.err) {
		t.Fatalf("ReadMsgFromTCP error = %v, want %v", err, r.err)
	}
	if r.maxRead > maxChunk {
		t.Fatalf("Read requested %d bytes for an incomplete body, want at most %d", r.maxRead, maxChunk)
	}
}
