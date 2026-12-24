package bot

import (
	"slices"
	"testing"
)

func TestCompareRegNumbers(t *testing.T) {
	want := []string{
		"", "7", "10", "A", "A-01", "A-1", "A-2", "A-9", "A-10", "A-10-2", "A-10-11", "A-10B", "A-100",
		"A-99999999999999999999998", "A-99999999999999999999999", "B-1", "B1", "BB-1",
	}

	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, compareRegNumbers)

	if !slices.Equal(got, want) {
		t.Errorf("sorted = %q\nwant     %q", got, want)
	}

	if c := compareRegNumbers("A-10", "A-10"); c != 0 {
		t.Errorf("the same number twice = %d, want 0", c)
	}
}
