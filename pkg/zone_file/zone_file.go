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

// Package zone_file implements a small in-memory DNS zone. It parses resource
// records from RFC 1035 zone file data and answers queries that exactly match a
// loaded record.
package zone_file

import (
	"io"
	"os"
	"strings"

	"github.com/miekg/dns"
)

// defaultTTL is used for records that do not specify a TTL and that are not
// covered by a $TTL directive.
const defaultTTL = 3600

// Matcher is a static set of resource records keyed by question.
//
// A Matcher is safe for concurrent use by multiple goroutines once loading has
// finished. Load and LoadFile must not be called concurrently with each other
// or with Search and Reply.
type Matcher struct {
	// m maps a question whose name is lower-cased to the records that answer
	// it. It is created lazily by Load, so the zero value is ready to use.
	m map[dns.Question][]dns.RR
}

// LoadFile reads a zone file from the file named by path and adds its records
// to m.
func (m *Matcher) LoadFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	return m.Load(f)
}

// Load parses zone file data from r and adds the records it contains to m.
// Loading is additive: records from successive calls accumulate, and records
// already loaded are kept even if a later call fails.
//
// The zone's origin is the DNS root, so owner names must be fully qualified.
// $INCLUDE directives are rejected, which keeps the parser from reading
// arbitrary files from disk.
func (m *Matcher) Load(r io.Reader) error {
	if m.m == nil {
		m.m = make(map[dns.Question][]dns.RR)
	}

	parser := dns.NewZoneParser(r, "", "")
	parser.SetDefaultTTL(defaultTTL)
	parser.SetIncludeAllowed(false)
	for {
		rr, ok := parser.Next()
		if !ok {
			break
		}
		h := rr.Header()
		q := dns.Question{
			Name:   strings.ToLower(h.Name),
			Qtype:  h.Rrtype,
			Qclass: h.Class,
		}
		m.m[q] = append(m.m[q], rr)
	}
	return parser.Err()
}

// Search returns the records that answer q, or nil if there is none. Names are
// compared case-insensitively.
//
// The returned records are copies owned by the caller, so they may be modified
// freely without affecting the Matcher.
func (m *Matcher) Search(q dns.Question) []dns.RR {
	rrs := m.lookup(q)
	if len(rrs) == 0 {
		return nil
	}
	c := make([]dns.RR, len(rrs))
	for i, rr := range rrs {
		c[i] = dns.Copy(rr)
	}
	return c
}

// lookup returns the records stored for q. The returned slice is owned by m and
// must not be modified by the caller.
func (m *Matcher) lookup(q dns.Question) []dns.RR {
	q.Name = strings.ToLower(q.Name)
	return m.m[q]
}

// Reply builds a reply to q from the records loaded into m. It returns nil if
// q is nil or if none of q's questions match, so that callers can fall through
// to the next plugin.
//
// The returned message contains copies of the stored records and never contains
// the query's EDNS0 OPT record.
func (m *Matcher) Reply(q *dns.Msg) *dns.Msg {
	if q == nil {
		return nil
	}
	var r *dns.Msg
	for _, question := range q.Question {
		rrs := m.lookup(question)
		if len(rrs) == 0 {
			continue
		}
		if r == nil {
			r = new(dns.Msg)
			r.SetReply(q)
		}
		for _, rr := range rrs {
			r.Answer = append(r.Answer, dns.Copy(rr))
		}
	}
	return r
}
