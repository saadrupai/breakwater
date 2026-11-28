package order

import "testing"

func TestTotal(t *testing.T) {
	if got := Total([]int64{100, 250}); got != 350 {
		t.Fatalf("got %d", got)
	}
}
