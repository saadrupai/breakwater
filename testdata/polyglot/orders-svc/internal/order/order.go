package order

// Total sums line items in cents.
func Total(prices []int64) int64 {
	var t int64
	for _, p := range prices {
		t += p
	}
	return t
}
