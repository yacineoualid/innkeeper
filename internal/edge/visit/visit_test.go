// SPDX-License-Identifier: AGPL-3.0-only

package visit

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSite(t *testing.T) {
	status, much := http.StatusOK, 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" || r.URL.Path != "/" || !strings.HasPrefix(r.UserAgent(), "Innkeeper-Check/") {
			t.Errorf("asked %s%s as %s", r.Host, r.URL, r.UserAgent())
		}
		w.Header().Set("Location", "https://elsewhere.test/")
		w.Header().Set("X-Much", strings.Repeat("x", much))
		w.WriteHeader(status)
	}))
	defer srv.Close()
	address := srv.Listener.Addr().String()
	for code, want := range map[int]string{200: "", 302: "", 401: "", 404: "", 500: "it answered 500 (Internal Server Error)", 502: "it answered 502 (Bad Gateway)", 599: "it answered 599"} {
		status = code
		if got, err := Site(t.Context(), address, "example.com"); got != want || err != nil {
			t.Errorf("%d: %q, %v", code, got, err)
		}
	}
	much, status = 2*maxHeader, http.StatusOK
	if got, err := Site(t.Context(), address, "example.com"); got != "the connection broke off" || err != nil {
		t.Errorf("an endless header: %q, %v", got, err)
	}
	if got, err := Site(t.Context(), address, "other.test"); got != "its certificate is for another name" || err != nil {
		t.Errorf("another name: %q, %v", got, err)
	}

	// Something listens, and hangs up.
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	if got, err := Site(t.Context(), ln.Addr().String(), "example.com"); got != "the connection broke off" || err != nil {
		t.Errorf("hung up: %q, %v", got, err)
	}
	_ = ln.Close()
	if got, err := Site(t.Context(), ln.Addr().String(), "example.com"); got != "" || !errors.Is(err, ErrNoEdge) {
		t.Errorf("nothing listens: %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := Site(ctx, address, "example.com"); got != "" || !errors.Is(err, context.Canceled) {
		t.Errorf("the agent stops: %q, %v", got, err)
	}
}

func TestCheckLeaf(t *testing.T) {
	end := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	cs := tls.ConnectionState{PeerCertificates: []*x509.Certificate{{DNSNames: []string{"a.test"}, NotAfter: end}}}
	if err := checkLeaf(cs, "a.test", end.Add(-time.Hour)); err != nil {
		t.Error(err)
	}
	if err := checkLeaf(cs, "a.test", end.Add(time.Hour)); err == nil || err.Error() != "its certificate ran out on 24 December 2026" {
		t.Errorf("ran out: %v", err)
	}
	if err := checkLeaf(tls.ConnectionState{}, "a.test", end); err == nil {
		t.Error("no certificate was fine")
	}
}
