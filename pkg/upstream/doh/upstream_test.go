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

package doh

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/IrineSistiana/mosdns/v5/pkg/dnsutils"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExchangeContext(t *testing.T) {
	query := []byte{0x12, 0x34, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	original := bytes.Clone(query)
	checked := make(chan error, 1)
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		wire, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
		if err == nil && (len(wire) != len(query) || wire[0] != 0 || wire[1] != 0 || r.Header.Get("Accept") != "application/dns-message") {
			err = errors.New("incorrect DoH request")
		}
		checked <- err
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(make([]byte, 12)))}, nil
	})
	u, err := NewUpstream("https://example.test/dns-query", rt, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := u.ExchangeContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-checked; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(query, original) || resp[0] != query[0] || resp[1] != query[1] {
		t.Fatalf("query modified or response ID not restored: query %x response %x", query, resp)
	}
}

func TestExchangeErrors(t *testing.T) {
	for _, tt := range []struct {
		name     string
		code     int
		body     string
		want     error
		contains string
	}{
		{name: "short response", code: 200, body: "short", want: dnsutils.ErrPayloadTooSmall},
		{name: "http error", code: 503, body: "unavailable", contains: "503"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tt.code, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			})
			u, err := NewUpstream("https://example.test", rt, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, err = u.ExchangeContext(context.Background(), make([]byte, 12))
			if err == nil || tt.want != nil && !errors.Is(err, tt.want) || tt.contains != "" && !strings.Contains(err.Error(), tt.contains) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
