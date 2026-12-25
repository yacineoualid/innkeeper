// SPDX-License-Identifier: AGPL-3.0-only

// Wildcard gets a certificate for *.shop.example with the library that the edge
// has (ADR-0036). It puts the record that the authority wants into a PowerDNS on
// this machine, over its API's socket.
//
//	wildcard SOCKET DIRECTORY-URL
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"
)

// records changes zones over PowerDNS's API.
type records struct{ client *http.Client }

func (r records) change(ctx context.Context, zone, how string, recs []libdns.Record) ([]libdns.Record, error) {
	for _, rec := range recs {
		rr := rec.RR()
		body, err := json.Marshal(map[string]any{"rrsets": []any{map[string]any{
			"name": rr.Name + "." + zone, "type": rr.Type, "ttl": 60, "changetype": how,
			"records": []any{map[string]any{"content": fmt.Sprintf("%q", rr.Data), "disabled": false}},
		}}})
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPatch, "http://pdns/api/v1/servers/localhost/zones/"+zone, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-API-Key", "k")
		res, err := r.client.Do(req)
		if err != nil {
			return nil, err
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			return nil, fmt.Errorf("%s %s: %s", how, rr.Name, res.Status)
		}
	}
	return recs, nil
}

func (r records) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	return r.change(ctx, zone, "EXTEND", recs)
}

func (r records) DeleteRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	return r.change(ctx, zone, "PRUNE", recs)
}

func run(socket, directory string) error {
	dir, err := os.MkdirTemp("", "wildcard")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	var dialer net.Dialer
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", socket) //nolint:gosec // the trial's own
	}}}
	certmagic.Default.Storage = &certmagic.FileStorage{Path: dir}
	config := certmagic.NewDefault()
	config.Issuers = []certmagic.Issuer{certmagic.NewACMEIssuer(config, certmagic.ACMEIssuer{
		CA: directory, Email: "a@example.com", Agreed: true,
		DNS01Solver: &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{
			DNSProvider: records{client}, Resolvers: []string{"127.0.0.1:5300"}, PropagationTimeout: time.Minute,
		}},
	})}
	start := time.Now()
	if err := config.ObtainCertSync(context.Background(), "*.shop.example"); err != nil {
		return err
	}
	fmt.Printf("a certificate for *.shop.example after %.1f s\n", time.Since(start).Seconds())
	return nil
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "wildcard SOCKET DIRECTORY-URL")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "no certificate:", err)
		os.Exit(1)
	}
}
