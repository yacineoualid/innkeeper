// SPDX-License-Identifier: AGPL-3.0-only

// Package visit asks a server's own edge for a site's first page, as a visitor
// would (ADR-0029, decision 6).
package visit

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

const (
	// Address is where the node's edge answers.
	Address = "127.0.0.1:443"
	// timeout is how long a site may take to answer.
	timeout = 10 * time.Second
	// maxHeader is how large the header of an answer may be.
	maxHeader = 1 << 20
)

// ErrNoEdge means that the edge cannot be reached at all, which says nothing
// about a site.
var ErrNoEdge = errors.New("the edge does not answer")

// Site asks for a host's first page over HTTPS at address. It returns what
// is wrong, or ErrNoEdge if nothing listens there.
func Site(ctx context.Context, address, host string) (string, error) {
	var refused bool
	client := &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DisableKeepAlives: true,
			// What a project's program answers must not fill the memory.
			MaxResponseHeaderBytes: maxHeader,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: 5 * time.Second}
				conn, err := d.DialContext(ctx, network, address)
				refused = err != nil
				return conn, err
			},
			TLSClientConfig: &tls.Config{
				ServerName: host, MinVersion: tls.VersionTLS12,
				// Whether browsers trust who issued it is not for this check to
				// say: the edge may be told to use another authority.
				InsecureSkipVerify: true, //nolint:gosec // the name and the time are checked below, and it is this server's own edge
				VerifyConnection:   func(cs tls.ConnectionState) error { return checkLeaf(cs, host, time.Now()) },
			},
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Innkeeper-Check/1.0")
	resp, err := client.Do(req)
	if err != nil {
		var bad certificateError
		var late net.Error
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case refused:
			return "", ErrNoEdge
		case errors.As(err, &bad):
			return string(bad), nil
		case errors.As(err, &late) && late.Timeout():
			return fmt.Sprintf("it did not answer within %d seconds", int(timeout.Seconds())), nil
		}
		return "the connection broke off", nil
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		if text := http.StatusText(resp.StatusCode); text != "" {
			return fmt.Sprintf("it answered %d (%s)", resp.StatusCode, text), nil
		}
		return fmt.Sprintf("it answered %d", resp.StatusCode), nil
	}
	return "", nil
}

// certificateError is what is wrong with a site's certificate, for people.
type certificateError string

func (e certificateError) Error() string { return string(e) }

func checkLeaf(cs tls.ConnectionState, host string, now time.Time) error {
	if len(cs.PeerCertificates) == 0 {
		return certificateError("it has no certificate")
	}
	leaf := cs.PeerCertificates[0]
	switch {
	case leaf.VerifyHostname(host) != nil:
		return certificateError("its certificate is for another name")
	case now.After(leaf.NotAfter):
		return certificateError("its certificate ran out on " + leaf.NotAfter.UTC().Format("2 January 2006"))
	}
	return nil
}
