package issue

import (
	"context"
	"errors"
	"testing"

	"wbsync/internal/wbclient"
)

func apiErr(status int, body string) error {
	return &wbclient.APIError{Method: "PUT", URL: "u", Status: status, Body: body}
}

func TestFromErrorClassifies(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code string
	}{
		{"rate limited", apiErr(429, `{"detail":"limited by marketplace"}`), "rate_limited"},
		{"banned", apiErr(429, `{"detail":"limited by marketplace: banned for repeated 429"}`), "banned"},
		{"unauthorized", apiErr(401, ""), "unauthorized"},
		{"not found", apiErr(404, ""), "not_found"},
		{"server", apiErr(503, ""), "server"},
		{"network", errors.New("dial tcp: connection refused"), "network"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := FromError(c.err)
			if got == nil || got.Code != c.code {
				t.Fatalf("code = %+v, want %s", got, c.code)
			}
			if got.Title == "" || got.Message == "" || len(got.Actions) == 0 {
				t.Fatalf("issue lacks human text or actions: %+v", got)
			}
		})
	}
}

func TestCancelledIsNotAnIssue(t *testing.T) {
	if FromError(context.Canceled) != nil {
		t.Fatal("cancelled context must not produce an issue")
	}
}

func TestBannedBlocksRetryAction(t *testing.T) {
	got := FromError(apiErr(429, "banned for repeated 429"))
	for _, a := range got.Actions {
		if a == ActionRetryNow {
			t.Fatal("banned issue must not offer a retry button")
		}
	}
}
