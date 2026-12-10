package main

import (
	"slices"
	"testing"
)

// The same order number always gives the same order (Back and reload show the same question),
// every question appears once, and different numbers give different orders.
func TestBoardOrder(t *testing.T) {
	items := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	a, b := boardOrder(items, 42), boardOrder(items, 42)
	if !slices.Equal(a, b) {
		t.Fatalf("same number, different orders: %v %v", a, b)
	}
	sorted := slices.Clone(a)
	slices.Sort(sorted)
	if !slices.Equal(sorted, items) {
		t.Fatalf("not every question once: %v", a)
	}
	if slices.Equal(a, boardOrder(items, 43)) && slices.Equal(a, boardOrder(items, 44)) {
		t.Fatalf("different numbers, same order")
	}
	if !slices.Equal(items, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}) {
		t.Fatalf("the set's own list was changed")
	}
}
