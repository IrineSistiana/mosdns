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
	"github.com/mitchellh/mapstructure"
	"golang.org/x/exp/constraints"
)

// SetDefaultNum sets *p to d if *p is zero.
func SetDefaultNum[K constraints.Integer | constraints.Float](p *K, d K) {
	if *p == 0 {
		*p = d
	}
}

// SetDefaultUnsignNum sets *p to d if *p is not positive (i.e. zero or
// negative). It is meant for values that must be non-negative, such as sizes
// and timeouts.
func SetDefaultUnsignNum[K constraints.Integer | constraints.Float](p *K, d K) {
	if *p <= 0 {
		*p = d
	}
}

// SetDefaultString sets *p to d if *p is empty.
func SetDefaultString(p *string, d string) {
	if len(*p) == 0 {
		*p = d
	}
}

// CheckNumRange reports whether min <= v <= max.
func CheckNumRange[K constraints.Integer | constraints.Float](v, min, max K) bool {
	return v >= min && v <= max
}

// WeakDecode decodes in into output using weakly typed conversions, so that,
// for example, a string "42" can be decoded into an int field.
//
// Struct fields are matched by their "yaml" tag. Decoding is strict about
// unknown keys: if in contains a key that does not map to a field of output,
// WeakDecode returns an error. This is intentional, so that a mistyped config
// key fails loudly instead of being silently ignored.
func WeakDecode(in any, output any) error {
	config := &mapstructure.DecoderConfig{
		ErrorUnused:      true,
		Result:           output,
		WeaklyTypedInput: true,
		TagName:          "yaml",
	}

	decoder, err := mapstructure.NewDecoder(config)
	if err != nil {
		return err
	}

	return decoder.Decode(in)
}
