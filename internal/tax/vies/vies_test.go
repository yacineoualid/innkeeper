// SPDX-License-Identifier: AGPL-3.0-only

package vies

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/tax"
)

var (
	other = tax.Number{Prefix: "DE", Rest: "123456789"}
	own   = tax.Number{Prefix: "FR", Rest: "12345678901"}
)

// TestCheck has the answers that VIES gave on 2026-12-26, from its test service and to a
// real question.
func TestCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   Answer
		later  bool
	}{
		"good": {
			200, `{"countryCode":"IE","vatNumber":"6388047V","requestDate":"2026-12-26T21:48:53.643Z","valid":true,"requestIdentifier":"WAPIAAAAY1","name":"SOME  FIRM LIMITED ","address":"3RD FLOOR\n\n  SOME STREET","traderName":"---"}`,
			Answer{Valid: true, Name: "SOME FIRM LIMITED", Address: "3RD FLOOR\nSOME STREET", Proof: "WAPIAAAAY1"},
			false,
		},
		"not good":         {200, `{"requestDate":"2026-12-26T21:51:49.824Z","valid":false,"requestIdentifier":"","name":"---","address":"---"}`, Answer{}, false},
		"no such number":   {200, `{"actionSucceed":false,"errorWrappers":[{"error":"INVALID_INPUT"}]}`, Answer{}, false},
		"out for a while":  {200, `{"actionSucceed":false,"errorWrappers":[{"error":"MS_UNAVAILABLE"}]}`, Answer{}, true},
		"too many ask":     {200, `{"actionSucceed":false,"errorWrappers":[{"error":"GLOBAL_MAX_CONCURRENT_REQ"}]}`, Answer{}, true},
		"we are shut out":  {200, `{"actionSucceed":false,"errorWrappers":[{"error":"IP_BLOCKED"}]}`, Answer{}, true},
		"nothing at all":   {200, `{}`, Answer{}, true},
		"an error page":    {503, `<html>Service Unavailable</html>`, Answer{}, true},
		"a page instead":   {200, `<html>Maintenance</html>`, Answer{}, true},
		"valid, and a 500": {500, `{"valid":true}`, Answer{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q question
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q != (question{"DE", "123456789", "FR", "12345678901"}) {
					t.Errorf("asked %+v, %v", q, err)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			got, err := (&Client{URL: srv.URL}).Check(t.Context(), other, &own)
			if errors.Is(err, ErrLater) != tc.later || err != nil && !tc.later {
				t.Fatalf("%+v, %v", got, err)
			}
			got.At = tc.want.At
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestCheckWithoutProof: if VIES does not know who asks, the question is asked again
// without that.
func TestCheckWithoutProof(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		var q question
		_ = json.NewDecoder(r.Body).Decode(&q)
		if q.ByNumber != "" {
			_, _ = w.Write([]byte(`{"actionSucceed":false,"errorWrappers":[{"error":"INVALID_REQUESTER_INFO"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"valid":true}`))
	}))
	defer srv.Close()
	if got, err := (&Client{URL: srv.URL}).Check(t.Context(), other, &own); err != nil || !got.Valid || got.Proof != "" || n != 2 {
		t.Errorf("%+v, %v after %d questions", got, err, n)
	}
}

func TestCheckNobodyThere(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	if _, err := (&Client{URL: srv.URL}).Check(t.Context(), other, nil); !errors.Is(err, ErrLater) {
		t.Errorf("a closed door: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (&Client{URL: srv.URL}).Check(ctx, other, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("nobody waits any more: %v", err)
	}
}
