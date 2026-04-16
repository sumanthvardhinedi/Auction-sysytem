package bidding

import "testing"

func TestGetNextIncrement(t *testing.T) {
	cases := []struct {
		current int64
		want    int64
	}{
		{9999, 500},
		{10000, 1000},
		{50000, 2500},
		{100000, 5000},
		{500000, 25000},
		{2000000, 100000},
		{10000000, 500000},
	}
	for _, tc := range cases {
		got := getNextIncrement(tc.current)
		if got != tc.want {
			t.Fatalf("increment(%d) got=%d want=%d", tc.current, got, tc.want)
		}
	}
}
