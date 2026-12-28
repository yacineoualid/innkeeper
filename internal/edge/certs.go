// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"cmp"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// certificates lists the certificates in Caddy's storage, soonest to
// expire first. Caddy keeps each one at
// certificates/<issuer>/<name>/<name>.crt; a file it cannot read is left
// out rather than failing the list.
func certificates(storage string) ([]edgeapi.Certificate, error) {
	if storage == "" {
		return nil, nil
	}
	files, err := filepath.Glob(filepath.Join(storage, "certificates", "*", "*", "*.crt"))
	if err != nil {
		return nil, fmt.Errorf("edge: list certificates: %w", err)
	}
	out := make([]edgeapi.Certificate, 0, len(files))
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // a file in the edge's own storage
		if err != nil {
			continue
		}
		block, _ := pem.Decode(b)
		if block == nil || block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		host := c.Subject.CommonName
		if len(c.DNSNames) > 0 {
			host = c.DNSNames[0]
		}
		out = append(out, edgeapi.Certificate{Host: host, Issuer: c.Issuer.CommonName, NotAfter: c.NotAfter.UTC()})
	}
	slices.SortFunc(out, soonest)
	return out, nil
}

// soonest compares two certificates: the one that ends first comes first.
func soonest(a, b edgeapi.Certificate) int {
	return cmp.Or(a.NotAfter.Compare(b.NotAfter), cmp.Compare(a.Host, b.Host))
}
