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

package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/miekg/dns"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func requestWithDNS(method string, wire []byte) *http.Request {
	if method == http.MethodGet {
		r := httptest.NewRequest(method, "/dns-query?dns="+base64.RawURLEncoding.EncodeToString(wire), nil)
		r.Header.Set("Accept", "application/dns-message")
		return r
	}
	r := httptest.NewRequest(method, "/dns-query", bytes.NewReader(wire))
	r.Header.Set("Content-Type", "application/dns-message")
	return r
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

type errorResponseWriter struct{ header http.Header }

func (w *errorResponseWriter) Header() http.Header { return w.header }
func (*errorResponseWriter) WriteHeader(int)       {}
func (*errorResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestReadMsgFromReq(t *testing.T) {
	wire, err := testQuery(42).Pack()
	if err != nil {
		t.Fatal(err)
	}
	maxWire := make([]byte, dns.MaxMsgSize)
	copy(maxWire, wire)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		for _, tc := range []struct {
			name string
			wire []byte
			ok   bool
		}{
			{"normal", wire, true},
			{"maximum", maxWire, true},
			{"too large", append(bytes.Clone(maxWire), 0), false},
			{"malformed", []byte{1, 2}, false},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				got, err := ReadMsgFromReq(requestWithDNS(method, tc.wire))
				if (err == nil) != tc.ok {
					t.Fatalf("ReadMsgFromReq: %v, want success %v", err, tc.ok)
				}
				if tc.ok && (got.Id != 42 || len(got.Question) != 1 || got.Question[0].Name != "example.org.") {
					t.Fatalf("unexpected query: %v", got)
				}
			})
		}
	}
	badBase64 := httptest.NewRequest(http.MethodGet, "/?dns=%25", nil)
	badBase64.Header.Set("Accept", "application/dns-message")
	missingDNS := httptest.NewRequest(http.MethodGet, "/", nil)
	missingDNS.Header.Set("Accept", "application/dns-message")
	badBody := requestWithDNS(http.MethodPost, wire)
	badBody.Body = io.NopCloser(errorReader{})
	for name, req := range map[string]*http.Request{
		"unsupported method":      httptest.NewRequest(http.MethodPut, "/", nil),
		"missing GET media type":  httptest.NewRequest(http.MethodGet, "/?dns=abc", nil),
		"missing POST media type": httptest.NewRequest(http.MethodPost, "/", nil),
		"missing dns":             missingDNS, "invalid base64": badBase64, "body error": badBody,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadMsgFromReq(req); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestReadClientAddrFromXFF(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  netip.Addr
	}{
		{"192.0.2.1", netip.MustParseAddr("192.0.2.1")},
		{"192.0.2.1, 192.0.2.2", netip.MustParseAddr("192.0.2.1")},
		{"2001:db8::1, 192.0.2.2", netip.MustParseAddr("2001:db8::1")},
		{"", netip.Addr{}},
		{" 192.0.2.1", netip.Addr{}},
		{",192.0.2.1", netip.Addr{}},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := readClientAddrFromXFF(tc.input)
			if got != tc.want || (err == nil) != tc.want.IsValid() {
				t.Fatalf("address=%v error=%v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestHTTPHandler(t *testing.T) {
	wire, err := testQuery(12).Pack()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, remote, header, forwarded, serverName string
		wantAddr                                    netip.Addr
		status                                      int
		response                                    string
	}{
		{name: "remote address", remote: "192.0.2.1:1234", wantAddr: netip.MustParseAddr("192.0.2.1"), status: 200, response: "valid"},
		{name: "missing forwarded header", remote: "192.0.2.1:1234", header: "X-Forwarded-For", wantAddr: netip.MustParseAddr("192.0.2.1"), status: 200, response: "valid"},
		{name: "forwarded and TLS", remote: "192.0.2.1:1234", header: "X-Forwarded-For", forwarded: "2001:db8::1, 192.0.2.2", serverName: "dns.example", wantAddr: netip.MustParseAddr("2001:db8::1"), status: 200, response: "valid"},
		{name: "unix address", remote: "@socket", status: 200, response: "valid"},
		{name: "invalid forwarded", header: "X-Forwarded-For", forwarded: "bad", status: 400},
		{name: "nil response", status: 500, response: "nil"},
		{name: "unpackable response", status: 500, response: "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			type contextKey struct{}
			key := contextKey{}
			h := NewHttpHandler(handlerFunc(func(ctx context.Context, q *dns.Msg, meta QueryMeta) *dns.Msg {
				called = true
				if ctx.Value(key) != "request context" {
					t.Error("request context was not propagated")
				}
				if q.Id != 12 || meta.ClientAddr != tc.wantAddr || meta.ServerName != tc.serverName || meta.UrlPath != "/dns-query" || meta.FromUDP {
					t.Errorf("unexpected query/meta: %v, %+v", q, meta)
				}
				switch tc.response {
				case "nil":
					return nil
				case "invalid":
					return &dns.Msg{Question: []dns.Question{{Name: strings.Repeat("a", 64) + "."}}}
				default:
					return reply(q)
				}
			}), HttpHandlerOpts{GetSrcIPFromHeader: tc.header})
			req := requestWithDNS(http.MethodPost, wire)
			req = req.WithContext(context.WithValue(req.Context(), key, "request context"))
			req.RemoteAddr = tc.remote
			if tc.header != "" {
				req.Header.Set(tc.header, tc.forwarded)
			}
			if tc.serverName != "" {
				req.TLS = &tls.ConnectionState{ServerName: tc.serverName}
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.status || called != (tc.response != "") {
				t.Fatalf("status=%d called=%v", w.Code, called)
			}
			if tc.status == 200 {
				if got := w.Header().Get("Content-Type"); got != "application/dns-message" {
					t.Fatalf("content type: %q", got)
				}
				var got dns.Msg
				if err := got.Unpack(w.Body.Bytes()); err != nil || !got.Response || got.Id != 12 {
					t.Fatalf("invalid response: %v, %v", &got, err)
				}
			}
		})
	}
	t.Run("invalid request bypasses handler", func(t *testing.T) {
		h := NewHttpHandler(handlerFunc(func(context.Context, *dns.Msg, QueryMeta) *dns.Msg {
			t.Error("handler called")
			return nil
		}), HttpHandlerOpts{})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status: %d", w.Code)
		}
	})
	t.Run("write failure", func(t *testing.T) {
		var logs bytes.Buffer
		core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&logs), zapcore.WarnLevel)
		h := NewHttpHandler(handlerFunc(func(_ context.Context, q *dns.Msg, _ QueryMeta) *dns.Msg {
			return reply(q)
		}), HttpHandlerOpts{Logger: zap.New(core)})
		w := &errorResponseWriter{header: make(http.Header)}
		h.ServeHTTP(w, requestWithDNS(http.MethodGet, wire))
		if w.header.Get("Content-Type") != "application/dns-message" {
			t.Fatalf("content type: %q", w.header.Get("Content-Type"))
		}
		if !strings.Contains(logs.String(), "failed to write response") || !strings.Contains(logs.String(), "write failed") {
			t.Fatalf("write error log: %s", logs.String())
		}
	})
}
