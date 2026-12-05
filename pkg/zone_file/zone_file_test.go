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

package zone_file

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/miekg/dns"
)

const testZone = `
$TTL 3600
example.com.        IN  A       192.0.2.1
example.com.        IN  A       192.0.2.2
www.example.com.    IN  A       192.0.2.3
example.com.        IN  AAAA    2001:db8:10::1
example.com.        IN  MX      10 mail.example.com.
example.com.        IN  TXT     "v=spf1 -all"
`

func mustLoad(t *testing.T, zone string) *Matcher {
	t.Helper()
	m := new(Matcher)
	if err := m.Load(strings.NewReader(zone)); err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	return m
}

func query(name string, qtype uint16) *dns.Msg {
	q := new(dns.Msg)
	q.SetQuestion(name, qtype)
	return q
}

func TestMatcher_Reply(t *testing.T) {
	m := mustLoad(t, testZone)

	tests := []struct {
		name       string
		qname      string
		qtype      uint16
		wantNil    bool
		wantAnswer []string
	}{
		{
			name:       "multiple A records",
			qname:      "example.com.",
			qtype:      dns.TypeA,
			wantAnswer: []string{"192.0.2.1", "192.0.2.2"},
		},
		{
			name:       "subdomain A record",
			qname:      "www.example.com.",
			qtype:      dns.TypeA,
			wantAnswer: []string{"192.0.2.3"},
		},
		{
			name:       "AAAA record",
			qname:      "example.com.",
			qtype:      dns.TypeAAAA,
			wantAnswer: []string{"2001:db8:10::1"},
		},
		{
			name:       "MX record",
			qname:      "example.com.",
			qtype:      dns.TypeMX,
			wantAnswer: []string{"10 mail.example.com."},
		},
		{
			name:       "TXT record",
			qname:      "example.com.",
			qtype:      dns.TypeTXT,
			wantAnswer: []string{"v=spf1 -all"},
		},
		{
			name:    "type mismatch",
			qname:   "example.com.",
			qtype:   dns.TypeCNAME,
			wantNil: true,
		},
		{
			name:    "unknown name",
			qname:   "unknown.example.com.",
			qtype:   dns.TypeA,
			wantNil: true,
		},
		{
			// Lookups are exact matches, not wildcard or subdomain matches.
			name:    "parent of a loaded name",
			qname:   "com.",
			qtype:   dns.TypeA,
			wantNil: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := m.Reply(query(tc.qname, tc.qtype))
			if tc.wantNil {
				if r != nil {
					t.Fatalf("Reply() = %v, want nil", r)
				}
				return
			}
			if r == nil {
				t.Fatal("Reply() = nil, want a reply")
			}
			if !r.Response {
				t.Error("Reply() did not set the response bit")
			}
			if len(r.Question) != 1 || r.Question[0].Name != tc.qname || r.Question[0].Qtype != tc.qtype {
				t.Errorf("Reply() question = %v, want the original question", r.Question)
			}
			var got []string
			for _, rr := range r.Answer {
				switch v := rr.(type) {
				case *dns.A:
					got = append(got, v.A.String())
				case *dns.AAAA:
					got = append(got, v.AAAA.String())
				case *dns.MX:
					got = append(got, fmt.Sprintf("%d %s", v.Preference, v.Mx))
				case *dns.TXT:
					got = append(got, strings.Join(v.Txt, " "))
				default:
					t.Fatalf("unexpected answer type %T", rr)
				}
			}
			if len(got) != len(tc.wantAnswer) {
				t.Fatalf("Reply() answers = %v, want %v", got, tc.wantAnswer)
			}
			for i := range got {
				if got[i] != tc.wantAnswer[i] {
					t.Errorf("Reply() answer[%d] = %q, want %q", i, got[i], tc.wantAnswer[i])
				}
			}
		})
	}
}

func TestMatcher_CaseInsensitive(t *testing.T) {
	m := mustLoad(t, `
Example.COM.  IN  A  192.0.2.1
`)

	for _, name := range []string{"example.com.", "EXAMPLE.COM.", "ExAmPlE.CoM."} {
		if r := m.Reply(query(name, dns.TypeA)); r == nil {
			t.Fatalf("Reply(%q) = nil, want a reply", name)
		}
	}
}

func TestMatcher_ReplyKeepsAllQuestions(t *testing.T) {
	m := mustLoad(t, testZone)

	q := new(dns.Msg)
	q.Question = []dns.Question{
		{Name: "example.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET},
		{Name: "www.example.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET},
	}
	r := m.Reply(q)
	if r == nil {
		t.Fatal("Reply() = nil, want a reply")
	}
	if len(r.Answer) != 3 {
		t.Fatalf("Reply() has %d answers, want 3", len(r.Answer))
	}
}

func TestMatcher_ReplyIgnoresEDNS0(t *testing.T) {
	m := mustLoad(t, testZone)

	q := query("example.com.", dns.TypeA)
	q.SetEdns0(1232, false)

	r := m.Reply(q)
	if r == nil {
		t.Fatal("Reply() = nil, want a reply")
	}
	for _, rr := range r.Extra {
		if rr.Header().Rrtype == dns.TypeOPT {
			t.Fatal("Reply() copied the query's OPT record into the reply")
		}
	}
}

func TestMatcher_ReplyReturnsCopies(t *testing.T) {
	m := mustLoad(t, testZone)

	r1 := m.Reply(query("example.com.", dns.TypeA))
	r2 := m.Reply(query("example.com.", dns.TypeA))
	if r1 == nil || r2 == nil {
		t.Fatal("Reply() = nil, want replies")
	}

	// Mutating one reply must not affect later replies.
	r1.Answer[0].Header().Ttl = 1
	r1.Answer[0].Header().Name = "mutated.example.com."
	if got := r2.Answer[0].Header(); got.Ttl == 1 || got.Name == "mutated.example.com." {
		t.Fatalf("Reply() results share RR pointers: got %+v", got)
	}

	r3 := m.Reply(query("example.com.", dns.TypeA))
	if r3.Answer[0].Header().Ttl != 3600 {
		t.Fatalf("stored record was mutated, TTL = %d, want 3600", r3.Answer[0].Header().Ttl)
	}
}

func TestMatcher_Search(t *testing.T) {
	m := mustLoad(t, testZone)

	rrs := m.Search(dns.Question{Name: "EXAMPLE.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET})
	if len(rrs) != 2 {
		t.Fatalf("Search() returned %d records, want 2", len(rrs))
	}

	// The returned slice must be owned by the caller.
	rrs[0].Header().Ttl = 1
	rrs[0] = nil
	again := m.Search(dns.Question{Name: "example.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET})
	if len(again) != 2 || again[0] == nil || again[0].Header().Ttl != 3600 {
		t.Fatalf("Search() exposed internal records: %v", again)
	}

	if rrs := m.Search(dns.Question{Name: "example.com.", Qtype: dns.TypeCNAME, Qclass: dns.ClassINET}); rrs != nil {
		t.Fatalf("Search() = %v, want nil for a missing type", rrs)
	}
	if rrs := m.Search(dns.Question{Name: "missing.example.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET}); rrs != nil {
		t.Fatalf("Search() = %v, want nil for a missing name", rrs)
	}
}

func TestMatcher_DefaultTTL(t *testing.T) {
	m := mustLoad(t, "example.com. IN A 192.0.2.1\n")

	rrs := m.Search(dns.Question{Name: "example.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET})
	if len(rrs) != 1 {
		t.Fatalf("Search() returned %d records, want 1", len(rrs))
	}
	if ttl := rrs[0].Header().Ttl; ttl != defaultTTL {
		t.Fatalf("TTL = %d, want %d", ttl, defaultTTL)
	}
}

func TestMatcher_LoadIsAdditive(t *testing.T) {
	m := mustLoad(t, "a.example.com. IN A 192.0.2.1\n")
	if err := m.Load(strings.NewReader("b.example.com. IN A 192.0.2.2\n")); err != nil {
		t.Fatalf("second Load() error: %v", err)
	}

	for _, name := range []string{"a.example.com.", "b.example.com."} {
		if r := m.Reply(query(name, dns.TypeA)); r == nil {
			t.Fatalf("Reply(%q) = nil after additive load", name)
		}
	}
}

func TestMatcher_LoadParseError(t *testing.T) {
	m := new(Matcher)
	if err := m.Load(strings.NewReader("bad.example.com. IN A not-an-ip\n")); err == nil {
		t.Fatal("Load() = nil error, want a parse error")
	}

	// Records parsed before the error are kept, which matches the historical
	// behavior of this package.
	m = new(Matcher)
	zone := "ok.example.com. IN A 192.0.2.1\nbad.example.com. IN A not-an-ip\n"
	if err := m.Load(strings.NewReader(zone)); err == nil {
		t.Fatal("Load() = nil error, want a parse error")
	}
	if r := m.Reply(query("ok.example.com.", dns.TypeA)); r == nil {
		t.Fatal("Reply() = nil, want records parsed before the error")
	}
}

func TestMatcher_LoadRejectsIncludes(t *testing.T) {
	m := new(Matcher)
	if err := m.Load(strings.NewReader("$INCLUDE /etc/passwd\nexample.com. IN A 192.0.2.1\n")); err == nil {
		t.Fatal("Load() = nil error, want $INCLUDE to be rejected")
	}
}

func TestMatcher_ZeroValue(t *testing.T) {
	m := new(Matcher)
	if rrs := m.Search(dns.Question{Name: "example.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET}); rrs != nil {
		t.Fatalf("Search() on an empty Matcher = %v, want nil", rrs)
	}
	if r := m.Reply(query("example.com.", dns.TypeA)); r != nil {
		t.Fatalf("Reply() on an empty Matcher = %v, want nil", r)
	}
}

func TestMatcher_ReplyNilMsg(t *testing.T) {
	m := mustLoad(t, testZone)
	if r := m.Reply(nil); r != nil {
		t.Fatalf("Reply(nil) = %v, want nil", r)
	}
}

func TestMatcher_LoadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.zone")
	if err := os.WriteFile(path, []byte(testZone), 0o600); err != nil {
		t.Fatal(err)
	}

	m := new(Matcher)
	if err := m.LoadFile(path); err != nil {
		t.Fatalf("LoadFile() error: %v", err)
	}
	if r := m.Reply(query("www.example.com.", dns.TypeA)); r == nil {
		t.Fatal("Reply() = nil after LoadFile")
	}

	if err := m.LoadFile(filepath.Join(dir, "missing.zone")); err == nil {
		t.Fatal("LoadFile() = nil error for a missing file")
	}
}

// TestMatcher_ConcurrentReply exercises the read path from multiple goroutines
// to catch races on the shared record table. Run with -race to make it
// meaningful.
func TestMatcher_ConcurrentReply(t *testing.T) {
	m := mustLoad(t, testZone)

	const goroutines = 8
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				r := m.Reply(query("example.com.", dns.TypeA))
				if r == nil || len(r.Answer) != 2 {
					t.Errorf("Reply() = %v, want 2 answers", r)
					return
				}
				// Simulate a downstream plugin rewriting TTLs in place.
				for _, rr := range r.Answer {
					rr.Header().Ttl = uint32(j)
				}
			}
		}()
	}
	wg.Wait()
}
