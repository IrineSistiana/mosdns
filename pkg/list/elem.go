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

package list

// Elem is a node of a List.
// An Elem must be created by NewElem before it is pushed into a list.
type Elem[V any] struct {
	prev, next *Elem[V]
	list       *List[V]

	// Value is the payload of the element. It may be modified in place while
	// the element is linked.
	Value V
}

// NewElem returns a new, unlinked element holding v.
func NewElem[V any](v V) *Elem[V] {
	return &Elem[V]{
		Value: v,
	}
}

// Prev returns the previous element in the list, or nil if e is the first
// element or is not linked into a list.
func (e *Elem[V]) Prev() *Elem[V] {
	return e.prev
}

// Next returns the next element in the list, or nil if e is the last element
// or is not linked into a list.
func (e *Elem[V]) Next() *Elem[V] {
	return e.next
}
