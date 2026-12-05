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
	"reflect"
	"testing"
)

func TestSetDefaultNum(t *testing.T) {
	tests := []struct {
		name string
		in   int
		def  int
		want int
	}{
		{name: "zero gets default", in: 0, def: 10, want: 10},
		{name: "non-zero is kept", in: 5, def: 10, want: 5},
		{name: "negative is kept", in: -5, def: 10, want: -5},
		{name: "zero default keeps zero", in: 0, def: 0, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := tt.in
			SetDefaultNum(&v, tt.def)
			if v != tt.want {
				t.Fatalf("SetDefaultNum(%d, %d) = %d, want %d", tt.in, tt.def, v, tt.want)
			}
		})
	}
}

func TestSetDefaultNumFloat(t *testing.T) {
	v := 0.0
	SetDefaultNum(&v, 1.5)
	if v != 1.5 {
		t.Fatalf("got %v, want 1.5", v)
	}
}

func TestSetDefaultUnsignNum(t *testing.T) {
	tests := []struct {
		name string
		in   int
		def  int
		want int
	}{
		{name: "zero gets default", in: 0, def: 10, want: 10},
		{name: "positive is kept", in: 5, def: 10, want: 5},
		{name: "negative gets default", in: -5, def: 10, want: 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := tt.in
			SetDefaultUnsignNum(&v, tt.def)
			if v != tt.want {
				t.Fatalf("SetDefaultUnsignNum(%d, %d) = %d, want %d", tt.in, tt.def, v, tt.want)
			}
		})
	}
}

func TestSetDefaultString(t *testing.T) {
	tests := []struct {
		name string
		in   string
		def  string
		want string
	}{
		{name: "empty gets default", in: "", def: "d", want: "d"},
		{name: "non-empty is kept", in: "v", def: "d", want: "v"},
		{name: "whitespace is kept", in: " ", def: "d", want: " "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := tt.in
			SetDefaultString(&v, tt.def)
			if v != tt.want {
				t.Fatalf("SetDefaultString(%q, %q) = %q, want %q", tt.in, tt.def, v, tt.want)
			}
		})
	}
}

func TestCheckNumRange(t *testing.T) {
	tests := []struct {
		name   string
		v, min int
		max    int
		want   bool
	}{
		{name: "below min", v: -1, min: 0, max: 10, want: false},
		{name: "at min", v: 0, min: 0, max: 10, want: true},
		{name: "inside", v: 5, min: 0, max: 10, want: true},
		{name: "at max", v: 10, min: 0, max: 10, want: true},
		{name: "above max", v: 11, min: 0, max: 10, want: false},
		{name: "min equals max and matches", v: 3, min: 3, max: 3, want: true},
		{name: "min equals max and differs", v: 4, min: 3, max: 3, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CheckNumRange(tt.v, tt.min, tt.max); got != tt.want {
				t.Fatalf("CheckNumRange(%d, %d, %d) = %v, want %v", tt.v, tt.min, tt.max, got, tt.want)
			}
		})
	}
}

type testArgsStruct struct {
	A string `yaml:"1"`
	B []int  `yaml:"2"`
}

func TestWeakDecode(t *testing.T) {
	t.Run("tagged fields", func(t *testing.T) {
		got := new(testArgsStruct)
		in := map[string]any{
			"1": "test",
			"2": []int{1, 2, 3},
		}
		want := &testArgsStruct{A: "test", B: []int{1, 2, 3}}
		if err := WeakDecode(in, got); err != nil {
			t.Fatalf("WeakDecode() error = %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("WeakDecode() = %+v, want %+v", got, want)
		}
	})

	t.Run("weakly typed conversions", func(t *testing.T) {
		var got []byte
		if err := WeakDecode([]any{"1", 2, 3}, &got); err != nil {
			t.Fatalf("WeakDecode() error = %v", err)
		}
		if want := []byte{1, 2, 3}; !reflect.DeepEqual(got, want) {
			t.Fatalf("WeakDecode() = %v, want %v", got, want)
		}

		var n int
		if err := WeakDecode("42", &n); err != nil {
			t.Fatalf("WeakDecode() error = %v", err)
		}
		if n != 42 {
			t.Fatalf("WeakDecode() = %d, want 42", n)
		}
	})

	t.Run("unknown key is an error", func(t *testing.T) {
		got := new(testArgsStruct)
		in := map[string]any{
			"1": "test",
			"3": "unused",
		}
		if err := WeakDecode(in, got); err == nil {
			t.Fatal("WeakDecode() error = nil, want an error for the unknown key")
		}
	})
}
