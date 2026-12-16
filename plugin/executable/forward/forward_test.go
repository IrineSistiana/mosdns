package fastforward

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/IrineSistiana/mosdns/v5/coremain"
	"github.com/IrineSistiana/mosdns/v5/pkg/dnsutils"
	"github.com/IrineSistiana/mosdns/v5/pkg/pool"
	"github.com/IrineSistiana/mosdns/v5/pkg/server"
	"github.com/IrineSistiana/mosdns/v5/pkg/server_handler"
	"github.com/IrineSistiana/mosdns/v5/pkg/upstream/doh"
	"github.com/IrineSistiana/mosdns/v5/plugin/executable/sequence"
	"github.com/IrineSistiana/mosdns/v5/plugin/executable/sequence/fallback"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestValidateResponse(t *testing.T) {
	q := new(dns.Msg).SetQuestion("MiXeD.example.", dns.TypeA)
	for _, tc := range []struct {
		name   string
		modify func(*dns.Msg)
		err    string
	}{
		{"QR", func(r *dns.Msg) { r.Response = false }, "QR bit"},
		{"opcode", func(r *dns.Msg) { r.Opcode = dns.OpcodeNotify }, "opcode mismatch"},
		{"no question", func(r *dns.Msg) { r.Question = nil }, "expected one question"},
		{"extra question", func(r *dns.Msg) { r.Question = append(r.Question, r.Question[0]) }, "expected one question"},
		{"QNAME", func(r *dns.Msg) { r.Question[0].Name = "other.example." }, "question name mismatch"},
		{"QTYPE", func(r *dns.Msg) { r.Question[0].Qtype = dns.TypeAAAA }, "question type mismatch"},
		{"QCLASS", func(r *dns.Msg) { r.Question[0].Qclass = dns.ClassCHAOS }, "question class mismatch"},
		{"ASCII case", func(r *dns.Msg) { r.Question[0].Name = "mixed.EXAMPLE." }, ""},
		{"NXDOMAIN", func(r *dns.Msg) {
			r.Rcode = dns.RcodeNameError
			r.Ns = []dns.RR{dnsutils.FakeSOA("example.")}
		}, ""},
		{"NODATA", func(r *dns.Msg) { r.Ns = []dns.RR{dnsutils.FakeSOA("example.")} }, ""},
		{"CNAME", func(r *dns.Msg) {
			r.Answer = []dns.RR{&dns.CNAME{
				Hdr:    dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeCNAME, Class: dns.ClassINET},
				Target: "target.example.",
			}}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := new(dns.Msg).SetReply(q)
			tc.modify(r)
			err := validateResponse(r, q.Opcode, q.Question[0])
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestForwardDoHFallback(t *testing.T) {
	const queryID = 0x3456
	for _, tc := range []struct {
		name           string
		secondaryValid bool
		wantRcode      int
	}{
		{"invalid primary, valid secondary", true, dns.RcodeSuccess},
		{"both invalid", false, dns.RcodeServerFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var primaryCalls, secondaryCalls atomic.Int32
			primary := newTestDoHForward(t, &primaryCalls, func(r *dns.Msg) {
				r.Question[0].Qtype = dns.TypeAAAA
			})
			secondary := newTestDoHForward(t, &secondaryCalls, func(r *dns.Msg) {
				r.Question[0].Name = "mixed.EXAMPLE."
				r.Response = tc.secondaryValid
				if tc.secondaryValid {
					r.Answer = []dns.RR{&dns.CNAME{
						Hdr:    dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeCNAME, Class: dns.ClassINET},
						Target: "secondary.example.",
					}}
				}
			})
			m := coremain.NewTestMosdnsWithPlugins(map[string]any{"primary": primary, "secondary": secondary})
			f, err := fallback.Init(coremain.NewBP("fallback", m), &fallback.Args{
				Primary: "primary", Secondary: "secondary", Threshold: 60_000,
			})
			require.NoError(t, err)
			handler := server_handler.NewEntryHandler(server_handler.EntryHandlerOpts{Entry: f.(sequence.Executable)})

			q := new(dns.Msg).SetQuestion(`\077iXeD.example.`, dns.TypeA)
			q.Id = queryID
			payload := handler.Handle(t.Context(), q, server.QueryMeta{}, pool.PackBuffer)
			require.NotNil(t, payload)
			defer pool.ReleaseBuf(payload)
			r := new(dns.Msg)
			require.NoError(t, r.Unpack(*payload))
			require.True(t, r.Response)
			require.Equal(t, uint16(queryID), r.Id)
			require.Equal(t, tc.wantRcode, r.Rcode)
			require.Len(t, r.Question, 1)
			require.Equal(t, uint16(dns.TypeA), r.Question[0].Qtype)
			if tc.secondaryValid {
				require.Len(t, r.Answer, 1)
				cname, ok := r.Answer[0].(*dns.CNAME)
				require.True(t, ok)
				require.Equal(t, "secondary.example.", cname.Target)
			} else {
				require.Empty(t, r.Answer)
			}
			require.EqualValues(t, 1, primaryCalls.Load())
			require.EqualValues(t, 1, secondaryCalls.Load())
		})
	}
}

func newTestDoHForward(t *testing.T, calls *atomic.Int32, modify func(*dns.Msg)) *Forward {
	t.Helper()
	rt := testRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		wire, err := base64.RawURLEncoding.DecodeString(req.URL.Query().Get("dns"))
		if err != nil {
			return nil, err
		}
		q := new(dns.Msg)
		if err := q.Unpack(wire); err != nil {
			return nil, err
		}
		assert.Zero(t, q.Id, "DoH wire query ID")
		r := new(dns.Msg).SetReply(q)
		modify(r)
		wire, err = r.Pack()
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(wire))}, nil
	})
	u, err := doh.NewUpstream("https://resolver.example/dns-query", rt, nil)
	require.NoError(t, err)
	wrapper := newWrapper(0, UpstreamConfig{}, "")
	wrapper.u = testDoHUpstream{u}
	return &Forward{args: &Args{}, logger: zap.NewNop(), us: []*upstreamWrapper{wrapper}}
}

type testDoHUpstream struct{ *doh.Upstream }

func (testDoHUpstream) Close() error { return nil }

type testRoundTripper func(*http.Request) (*http.Response, error)

func (rt testRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return rt(req)
}
