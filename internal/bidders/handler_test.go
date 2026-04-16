package bidders

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegisterBidderInvalidJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bidders/x/register", strings.NewReader("{"))
	rr := httptest.NewRecorder()
	RegisterBidderHandler(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 got %d", rr.Code)
	}
}
