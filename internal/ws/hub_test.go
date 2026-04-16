package ws

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuctionFeedHandlerNonWebSocketRequest(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/ws/auctions/abc", nil)
	rr := httptest.NewRecorder()
	AuctionFeedHandler(rr, req)
	// Upgrade should fail fast for non-websocket request.
	if rr.Code == http.StatusOK {
		t.Fatalf("expected non-200 for plain HTTP request")
	}
}
