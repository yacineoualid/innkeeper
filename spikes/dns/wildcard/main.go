// A wildcard certificate with the library that the edge has, a record that a
// file-and-socket helper puts into PowerDNS, and Pebble as the authority.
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

type records struct{ c *http.Client }

func (r records) put(zone string, change string, rec libdns.Record) error {
	x := rec.RR()
	name := x.Name + "." + zone
	body, _ := json.Marshal(map[string]any{"rrsets": []any{map[string]any{"name": name, "type": x.Type, "ttl": 60, "changetype": change,
		"records": []any{map[string]any{"content": fmt.Sprintf("%q", x.Data), "disabled": false}}}}})
	req, _ := http.NewRequest("PATCH", "http://pdns/api/v1/servers/localhost/zones/"+zone, bytes.NewReader(body))
	req.Header.Set("X-API-Key", "k")
	res, err := r.c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 204 {
		return fmt.Errorf("status %s", res.Status)
	}
	return nil
}
func (r records) AppendRecords(_ context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	for _, x := range recs {
		if err := r.put(zone, "EXTEND", x); err != nil {
			return nil, err
		}
	}
	return recs, nil
}
func (r records) DeleteRecords(_ context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	for _, x := range recs {
		if err := r.put(zone, "PRUNE", x); err != nil {
			return nil, err
		}
	}
	return recs, nil
}

func main() {
	sock := os.Args[1]
	c := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return net.Dial("unix", sock) }}}
	dir, _ := os.MkdirTemp("", "wild")
	certmagic.Default.Storage = &certmagic.FileStorage{Path: dir}
	cfg := certmagic.NewDefault()
	iss := certmagic.NewACMEIssuer(cfg, certmagic.ACMEIssuer{CA: os.Args[2], Email: "a@example.com", Agreed: true, DNS01Solver: &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{
		DNSProvider: records{c}, Resolvers: []string{"127.0.0.1:5300"}, PropagationTimeout: time.Minute}}})
	cfg.Issuers = []certmagic.Issuer{iss}
	t := time.Now()
	if err := cfg.ObtainCertSync(context.Background(), "*.shop.example"); err != nil {
		fmt.Println("no certificate:", err)
		os.Exit(1)
	}
	fmt.Printf("a certificate for *.shop.example after %.1f s\n", time.Since(t).Seconds())
}
