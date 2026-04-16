package bidding

import "testing"

func TestParsePage(t *testing.T) {
	if got := parsePage(""); got != 1 {
		t.Fatalf("expected default page 1 got %d", got)
	}
	if got := parsePage("3"); got != 3 {
		t.Fatalf("expected page 3 got %d", got)
	}
	if got := parsePage("-1"); got != 1 {
		t.Fatalf("expected fallback page 1 got %d", got)
	}
}

func TestNullableProxy(t *testing.T) {
	if v := nullableProxy(BidRequest{BidType: "proxy", MaxAmount: 200}); v == nil {
		t.Fatalf("expected max amount for proxy bid")
	}
	if v := nullableProxy(BidRequest{BidType: "live", MaxAmount: 200}); v != nil {
		t.Fatalf("expected nil for live bid")
	}
}
