package main

import "testing"

func TestFilesPageBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		page, count, wantPage, start, end int
	}{
		{"empty", 3, 0, 0, 0, 0},
		{"negative", -1, 205, 0, 0, 100},
		{"first", 0, 205, 0, 0, 100},
		{"middle", 1, 205, 1, 100, 200},
		{"last", 2, 205, 2, 200, 205},
		{"exact", 1, 200, 1, 100, 200},
		{"shrink", 2, 100, 0, 0, 100},
		{"max", 49, 5000, 49, 4900, 5000},
		{"out-of-range", 999, 205, 2, 200, 205},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, start, end := filesPageBounds(tc.page, tc.count)
			if page != tc.wantPage || start != tc.start || end != tc.end {
				t.Fatalf("page/start/end = %d/%d/%d, want %d/%d/%d", page, start, end, tc.wantPage, tc.start, tc.end)
			}
		})
	}
}

func TestFilesPageAfterListing(t *testing.T) {
	for _, tc := range []struct {
		name              string
		page, count, want int
		reset             bool
	}{
		{"refresh-retain", 2, 205, 2, false},
		{"refresh-clamp", 2, 100, 0, false},
		{"new-grant", 2, 205, 0, true},
		{"changed-path", 2, 205, 0, true},
		{"empty-refresh", 2, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := filesPageAfterListing(tc.page, tc.count, tc.reset); got != tc.want {
				t.Fatalf("page = %d, want %d", got, tc.want)
			}
		})
	}
}
