package commands

import (
	"net/http"
	"testing"

	"github.com/tidwall/gjson"
)

// The API requires the properties attribute, so it is always in the body.
func TestEventsCreateAlwaysSendsProperties(t *testing.T) {
	handler := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) }
	for _, tc := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"no flag", nil, `{}`},
		{"null", []string{"--properties", "null"}, `{}`},
		{"object", []string{"--properties", `{"size":"L"}`}, `{"size":"L"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"events", "create", "--metric-name", "Viewed Page", "--profile-email", "user@example.com"}, tc.flags...)
			_, _, reqs, err := runAPI(t, handler, args...)
			if err != nil || len(reqs) != 1 {
				t.Fatalf("err = %v, requests = %d", err, len(reqs))
			}
			if got := gjson.Get(reqs[0].body, "data.attributes.properties").Raw; got != tc.want {
				t.Errorf("properties = %q, want %q; body %s", got, tc.want, reqs[0].body)
			}
		})
	}
}
