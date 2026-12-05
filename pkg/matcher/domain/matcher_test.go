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

package domain

import (
	"reflect"
	"testing"
)

func assertFunc[T any](t *testing.T, m Matcher[T]) func(domain string, wantBool bool, wantV any) {
	return func(domain string, wantBool bool, wantV any) {
		t.Helper()
		v, ok := m.Match(domain)
		if ok != wantBool {
			t.Fatalf("%s, wantBool = %v, got = %v", domain, wantBool, ok)
		}

		if !reflect.DeepEqual(v, wantV) {
			t.Fatalf("%s, wantV = %v, got = %v", domain, wantV, v)
		}
	}
}

type aStr struct {
	s string
}

func s(str string) *aStr {
	return &aStr{s: str}
}

func (a *aStr) Append(v any) {
	a.s = a.s + v.(*aStr).s
}

func TestDomainMatcher(t *testing.T) {
	m := NewSubDomainMatcher[any]()
	add := func(domain string, v any) {
		m.Add(domain, v)
	}
	assert := assertFunc[any](t, m)

	add("cn", nil)
	assertInt(t, 1, m.Len())
	assert("cn", true, nil)
	assert("a.cn.", true, nil)
	assert("a.com", false, nil)
	add("a.b.com", nil)
	assertInt(t, 2, m.Len())
	assert("a.b.com.", true, nil)
	assert("q.w.e.r.a.b.com.", true, nil)
	assert("b.com.", false, nil)

	// test replace
	add("append", 0)
	assertInt(t, 3, m.Len())
	assert("append.", true, 0)
	add("append.", 1)
	assert("append.", true, 1)
	add("append", nil)
	assert("append.", true, nil)

	// test sub domain
	add("sub", 1)
	assertInt(t, 4, m.Len())
	add("a.sub", 2)
	assertInt(t, 5, m.Len())
	assert("sub", true, 1)
	assert("b.sub", true, 1)
	assert("a.sub", true, 2)
	assert("a.a.sub", true, 2)

	// test case-insensitive
	add("UPpER", 1)
	assert("LowER.Upper", true, 1)

	// root match
	add(".", 9)
	assert("any.domain", true, 9)
}

func assertInt(t testing.TB, want, got int) {
	t.Helper()
	if want != got {
		t.Errorf("assertion failed: want %d, got %d", want, got)
	}
}

func Test_FullMatcher(t *testing.T) {
	m := NewFullMatcher[any]()
	assert := assertFunc[any](t, m)
	add := func(domain string, v any) {
		m.Add(domain, v)
	}

	add("cn", nil)
	assert("cn", true, nil)
	assert("a.cn", false, nil)
	add("test.test", nil)
	assert("test.test", true, nil)
	assert("test.a.test", false, nil)

	// test replace
	add("append", 0)
	assert("append", true, 0)
	add("append", 1)
	assert("append", true, 1)
	add("append", nil)
	assert("append", true, nil)

	assertInt(t, m.Len(), 3)

	// test case-insensitive
	add("UPpER", 1)
	assert("Upper", true, 1)
}

func Test_KeywordMatcher(t *testing.T) {
	m := NewKeywordMatcher[any]()
	add := func(domain string, v any) {
		m.Add(domain, v)
	}

	assert := assertFunc[any](t, m)

	add("123", s("a"))
	assert("123456.cn", true, s("a"))
	assert("111123.com", true, s("a"))
	assert("111111.cn", false, nil)
	add("example.com", nil)
	assert("sub.example.com", true, nil)
	assert("example_sub.com", false, nil)

	// test replace
	add("append", 0)
	assert("append", true, 0)
	add("append", 1)
	assert("append", true, 1)
	add("append", nil)
	assert("append", true, nil)

	assertInt(t, m.Len(), 3)

	// test case-insensitive
	add("UPpER", 1)
	assert("L.Upper.U", true, 1)
}

func Test_RegexMatcher(t *testing.T) {
	m := NewRegexMatcher[any]()
	add := func(expr string, v any, wantErr bool) {
		err := m.Add(expr, v)
		if (err != nil) != wantErr {
			t.Fatalf("%s: want err %v, got %v", expr, wantErr, err != nil)
		}
	}

	assert := assertFunc[any](t, m)

	expr := "^github-production-release-asset-[0-9a-za-z]{6}\\.s3\\.amazonaws\\.com$"
	add(expr, nil, false)
	assert("github-production-release-asset-000000.s3.amazonaws.com", true, nil)
	assert("github-production-release-asset-aaaaaa.s3.amazonaws.com", true, nil)
	assert("github-production-release-asset-aa.s3.amazonaws.com", false, nil)
	assert("prefix_github-production-release-asset-000000.s3.amazonaws.com", false, nil)
	assert("github-production-release-asset-000000.s3.amazonaws.com.suffix", false, nil)

	expr = "^example"
	add(expr, nil, false)
	assert("example.com", true, nil)
	assert("sub.example.com", false, nil)

	// test replace
	add("append", 0, false)
	assert("append", true, 0)
	add("append", 1, false)
	assert("append", true, 1)
	add("append", nil, false)
	assert("append", true, nil)

	expr = "*"
	add(expr, nil, true)
}

// TestSubDomainMatcher_Len_RootRule guards against Len() undercounting the
// match-all rule stored at the root node. domain_set drops a set whose Len()
// is 0, so a root rule must be counted.
func TestSubDomainMatcher_Len_RootRule(t *testing.T) {
	tests := []struct {
		name    string
		rules   []string
		wantLen int
	}{
		{"empty", nil, 0},
		{"single", []string{"example.com"}, 1},
		{"root dot only", []string{"."}, 1},
		{"root empty only", []string{""}, 1},
		{"root and sub", []string{".", "example.com"}, 2},
		{"sub domain chain", []string{"com", "example.com", "a.example.com"}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewSubDomainMatcher[struct{}]()
			for _, r := range tt.rules {
				if err := m.Add(r, struct{}{}); err != nil {
					t.Fatalf("Add(%q): %v", r, err)
				}
			}
			assertInt(t, tt.wantLen, m.Len())
		})
	}
}

func TestMixMatcher_Len(t *testing.T) {
	m := NewMixMatcher[struct{}]()
	m.SetDefaultMatcher(MatcherDomain)
	assertInt(t, 0, m.Len())

	rules := []string{
		".",
		"example.com",
		"full:www.example.com",
		"keyword:tracker",
		"regexp:^ads[0-9]+\\.example\\.com$",
	}
	for _, r := range rules {
		if err := m.Add(r, struct{}{}); err != nil {
			t.Fatalf("Add(%q): %v", r, err)
		}
	}
	assertInt(t, len(rules), m.Len())
}

// Test_KeywordMatcher_Deterministic verifies that when multiple keywords match,
// the value of the first added keyword wins instead of a random map entry.
func Test_KeywordMatcher_Deterministic(t *testing.T) {
	m := NewKeywordMatcher[string]()
	if err := m.Add("example", "first"); err != nil {
		t.Fatal(err)
	}
	if err := m.Add("example.com", "second"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		v, ok := m.Match("sub.example.com")
		if !ok || v != "first" {
			t.Fatalf("Match() = %q, %v; want \"first\", true", v, ok)
		}
	}

	// Updating an existing keyword keeps its original position.
	if err := m.Add("example", "updated"); err != nil {
		t.Fatal(err)
	}
	if v, ok := m.Match("sub.example.com"); !ok || v != "updated" {
		t.Fatalf("Match() after replace = %q, %v; want \"updated\", true", v, ok)
	}
}

// Test_RegexMatcher_Deterministic verifies that when multiple expressions match,
// the value of the first added expression wins instead of a random map entry.
func Test_RegexMatcher_Deterministic(t *testing.T) {
	m := NewRegexMatcher[string]()
	if err := m.Add("^a", "first"); err != nil {
		t.Fatal(err)
	}
	if err := m.Add("com$", "second"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		v, ok := m.Match("abc.com")
		if !ok || v != "first" {
			t.Fatalf("Match() = %q, %v; want \"first\", true", v, ok)
		}
	}

	// Re-adding an expression with a new value must not change its position.
	if err := m.Add("^a", "updated"); err != nil {
		t.Fatal(err)
	}
	if v, ok := m.Match("abc.com"); !ok || v != "updated" {
		t.Fatalf("Match() after replace = %q, %v; want \"updated\", true", v, ok)
	}
}

// TestMixMatcher_Add_Errors covers the error paths of MixMatcher.Add.
func TestMixMatcher_Add_Errors(t *testing.T) {
	t.Run("no default matcher", func(t *testing.T) {
		m := NewMixMatcher[struct{}]()
		if err := m.Add("example.com", struct{}{}); err != ErrNodefaultMatcher {
			t.Fatalf("Add() = %v, want %v", err, ErrNodefaultMatcher)
		}
	})

	t.Run("unsupported type", func(t *testing.T) {
		m := NewMixMatcher[struct{}]()
		m.SetDefaultMatcher(MatcherDomain)
		if err := m.Add("nope:example.com", struct{}{}); err == nil {
			t.Fatal("Add() = nil, want error")
		}
	})

	t.Run("explicit type overrides default", func(t *testing.T) {
		m := NewMixMatcher[struct{}]()
		m.SetDefaultMatcher(MatcherDomain)
		if err := m.Add("full:example.com", struct{}{}); err != nil {
			t.Fatalf("Add() = %v, want nil", err)
		}
		if _, ok := m.GetSubMatcher(MatcherFull).Match("example.com"); !ok {
			t.Fatal("full matcher should contain example.com")
		}
		if _, ok := m.GetSubMatcher(MatcherDomain).Match("example.com"); ok {
			t.Fatal("domain matcher should not contain example.com")
		}
	})

	t.Run("GetSubMatcher unknown type", func(t *testing.T) {
		m := NewMixMatcher[struct{}]()
		if sm := m.GetSubMatcher("unknown"); sm != nil {
			t.Fatalf("GetSubMatcher() = %v, want nil", sm)
		}
	})
}

func TestMixMatcher_Match_Priority(t *testing.T) {
	m := NewMixMatcher[string]()
	m.SetDefaultMatcher(MatcherDomain)
	rules := map[string]string{
		"example.com":            "domain",
		"full:example.com":       "full",
		"keyword:example":        "keyword",
		"regexp:^example\\.com$": "regexp",
	}
	for rule, v := range rules {
		if err := m.Add(rule, v); err != nil {
			t.Fatalf("Add(%q): %v", rule, err)
		}
	}
	// full > domain > regexp > keyword.
	if v, ok := m.Match("example.com"); !ok || v != "full" {
		t.Fatalf("Match(example.com) = %q, %v; want \"full\", true", v, ok)
	}
	if v, ok := m.Match("www.example.com"); !ok || v != "domain" {
		t.Fatalf("Match(www.example.com) = %q, %v; want \"domain\", true", v, ok)
	}
}
