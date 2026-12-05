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

// Package list implements a doubly linked list that hands out its elements.
//
// Unlike container/list, an Elem is allocated by the caller and can be pushed
// back into a list after it has been popped, which lets callers avoid an
// allocation per re-insertion. A List is not safe for concurrent use.
package list

// List is a doubly linked list of Elem values.
// The zero value is an empty list ready to use.
type List[V any] struct {
	front, back *Elem[V]
	length      int
}

// New returns an empty list.
func New[V any]() *List[V] {
	return &List[V]{}
}

// mustBeFreeElem panics if e is still linked into a list.
func mustBeFreeElem[V any](e *Elem[V]) {
	if e.prev != nil || e.next != nil || e.list != nil {
		panic("list: element is in use")
	}
}

// Front returns the first element of the list, or nil if the list is empty.
func (l *List[V]) Front() *Elem[V] {
	return l.front
}

// Back returns the last element of the list, or nil if the list is empty.
func (l *List[V]) Back() *Elem[V] {
	return l.back
}

// Len returns the number of elements in the list.
func (l *List[V]) Len() int {
	return l.length
}

// PushFront inserts e at the front of the list and returns it.
// It panics if e is already linked into a list.
func (l *List[V]) PushFront(e *Elem[V]) *Elem[V] {
	mustBeFreeElem(e)
	l.length++
	e.list = l
	if l.front == nil {
		l.front = e
		l.back = e
	} else {
		e.next = l.front
		l.front.prev = e
		l.front = e
	}
	return e
}

// PushBack inserts e at the back of the list and returns it.
// It panics if e is already linked into a list.
func (l *List[V]) PushBack(e *Elem[V]) *Elem[V] {
	mustBeFreeElem(e)
	l.length++
	e.list = l
	if l.back == nil {
		l.front = e
		l.back = e
	} else {
		e.prev = l.back
		l.back.next = e
		l.back = e
	}
	return e
}

// PopElem removes e from the list and returns it. The returned element is
// unlinked and can be pushed into a list again.
// It panics if e is nil or is not an element of this list.
func (l *List[V]) PopElem(e *Elem[V]) *Elem[V] {
	if e == nil {
		panic("list: nil element")
	}
	if e.list != l {
		panic("list: element does not belong to this list")
	}

	l.length--
	if p := e.prev; p != nil {
		p.next = e.next
	}
	if n := e.next; n != nil {
		n.prev = e.prev
	}
	if e == l.front {
		l.front = e.next
	}
	if e == l.back {
		l.back = e.prev
	}
	e.prev, e.next, e.list = nil, nil, nil
	return e
}
