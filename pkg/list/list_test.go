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

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeElems(n []int) []*Elem[int] {
	s := make([]*Elem[int], 0, len(n))
	for _, i := range n {
		s = append(s, NewElem(i))
	}
	return s
}

// forwardValues returns the element values from front to back.
func forwardValues[V any](l *List[V]) []V {
	s := make([]V, 0, l.Len())
	for e := l.Front(); e != nil; e = e.Next() {
		s = append(s, e.Value)
	}
	return s
}

// backwardValues returns the element values from back to front.
func backwardValues[V any](l *List[V]) []V {
	s := make([]V, 0, l.Len())
	for e := l.Back(); e != nil; e = e.Prev() {
		s = append(s, e.Value)
	}
	return s
}

func reverseCopy[V any](s []V) []V {
	r := make([]V, len(s))
	for i, v := range s {
		r[len(s)-1-i] = v
	}
	return r
}

// checkInvariants verifies the doubly linked structure, the recorded length,
// and that walking backward mirrors walking forward.
func checkInvariants[V any](t *testing.T, l *List[V]) {
	t.Helper()

	if l.Front() != nil && l.Front().Prev() != nil {
		t.Fatal("front element has a prev pointer")
	}
	if l.Back() != nil && l.Back().Next() != nil {
		t.Fatal("back element has a next pointer")
	}

	n := 0
	for e := l.Front(); e != nil; e = e.Next() {
		n++
		if e.Next() != nil && e.Next().Prev() != e {
			t.Fatal("broken next/prev links")
		}
		if e.Prev() != nil && e.Prev().Next() != e {
			t.Fatal("broken prev/next links")
		}
	}
	if n != l.Len() {
		t.Fatalf("length mismatch: walked %d elements, Len() = %d", n, l.Len())
	}
	assert.Equal(t, forwardValues(l), reverseCopy(backwardValues(l)))
}

func TestEmptyList(t *testing.T) {
	l := New[int]()
	assert.Equal(t, 0, l.Len())
	assert.Nil(t, l.Front())
	assert.Nil(t, l.Back())
	checkInvariants(t, l)

	// The zero value must also be usable.
	var zero List[int]
	assert.Equal(t, 0, zero.Len())
	assert.Nil(t, zero.Front())
}

func TestPush(t *testing.T) {
	t.Run("back", func(t *testing.T) {
		l := New[int]()
		for _, e := range makeElems([]int{1, 2, 3}) {
			assert.Same(t, e, l.PushBack(e))
		}
		assert.Equal(t, []int{1, 2, 3}, forwardValues(l))
		assert.Equal(t, []int{3, 2, 1}, backwardValues(l))
		checkInvariants(t, l)
	})

	t.Run("front", func(t *testing.T) {
		l := New[int]()
		for _, e := range makeElems([]int{1, 2, 3}) {
			assert.Same(t, e, l.PushFront(e))
		}
		assert.Equal(t, []int{3, 2, 1}, forwardValues(l))
		assert.Equal(t, []int{1, 2, 3}, backwardValues(l))
		checkInvariants(t, l)
	})

	t.Run("mixed", func(t *testing.T) {
		l := New[int]()
		es := makeElems([]int{1, 2, 3, 4})
		l.PushBack(es[0])
		l.PushFront(es[1])
		l.PushBack(es[2])
		l.PushFront(es[3])
		assert.Equal(t, []int{4, 2, 1, 3}, forwardValues(l))
		checkInvariants(t, l)
	})
}

func TestPopElem(t *testing.T) {
	tests := []struct {
		name string
		in   []int
		pop  int
		want []int
	}{
		{"front", []int{0, 1, 2}, 0, []int{1, 2}},
		{"mid", []int{0, 1, 2}, 1, []int{0, 2}},
		{"back", []int{0, 1, 2}, 2, []int{0, 1}},
		{"only", []int{0}, 0, []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := New[int]()
			es := makeElems(tt.in)
			for _, e := range es {
				l.PushBack(e)
			}
			checkInvariants(t, l)

			popped := l.PopElem(es[tt.pop])
			assert.Same(t, es[tt.pop], popped)
			assert.Equal(t, tt.in[tt.pop], popped.Value)
			// A popped element must be fully unlinked so it can be reused.
			assert.Nil(t, popped.Prev())
			assert.Nil(t, popped.Next())
			assert.Nil(t, popped.list)

			assert.Equal(t, tt.want, forwardValues(l))
			assert.Equal(t, len(tt.in)-1, l.Len())
			checkInvariants(t, l)

			// The popped element must be pushable again.
			l.PushBack(popped)
			assert.Equal(t, len(tt.in), l.Len())
			assert.Equal(t, popped.Value, l.Back().Value)
			checkInvariants(t, l)
		})
	}
}

func TestPopAll(t *testing.T) {
	l := New[int]()
	es := makeElems([]int{0, 1, 2, 3})
	for _, e := range es {
		l.PushBack(e)
	}
	for _, e := range es {
		l.PopElem(e)
	}
	assert.Equal(t, 0, l.Len())
	assert.Nil(t, l.Front())
	assert.Nil(t, l.Back())
	checkInvariants(t, l)
}

func TestPushPanicsOnLinkedElem(t *testing.T) {
	l := New[int]()
	e := NewElem(1)
	l.PushBack(e)

	assert.Panics(t, func() { l.PushBack(e) })
	assert.Panics(t, func() { l.PushFront(e) })
	// The failed pushes must not corrupt the list.
	assert.Equal(t, 1, l.Len())
	checkInvariants(t, l)
}

func TestPopElemPanics(t *testing.T) {
	l1 := New[int]()
	l2 := New[int]()
	e := NewElem(1)
	l1.PushBack(e)

	assert.Panics(t, func() { l1.PopElem(nil) }, "popping a nil element must panic")
	assert.Panics(t, func() { l2.PopElem(e) }, "popping a foreign element must panic")
	assert.Panics(t, func() { l1.PopElem(NewElem(2)) }, "popping an unlinked element must panic")

	assert.Equal(t, 1, l1.Len())
	checkInvariants(t, l1)
	require.NotNil(t, l1.Front())
	assert.Equal(t, 1, l1.Front().Value)
}
