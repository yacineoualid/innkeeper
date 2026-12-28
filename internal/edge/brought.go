// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/certmagic"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

func init() {
	caddy.RegisterModule(new(Brought))
}

// A site that comes from another server has a certificate already. The edge uses
// it until a week before it ends (ADR-0060, decision 12): so HTTPS works from
// the first visit, also while the domain's DNS still leads to the old server,
// where nobody could show a certificate authority that it is ours. Then the
// edge gets one of its own, as for every site.

// broughtLeft is how long a certificate must still be good to be used.
const broughtLeft = 7 * 24 * time.Hour

// maxBrought bounds how many there are: each is asked about at a handshake.
const maxBrought = 20000

// brought are those certificates, in a folder of the edge's storage.
type brought struct {
	mu     sync.Mutex
	dir    string // empty until it is read
	byFile map[string]*broughtOne
	byName map[string][]*broughtOne
}

type broughtOne struct {
	edgeapi.Brought
	cert *tls.Certificate
	file string
}

func parseBrought(b edgeapi.Brought) (*broughtOne, error) {
	if b.Owner == "" || len(b.Owner) > 64 {
		return nil, errors.New("a certificate needs an owner")
	}
	pem := []byte(b.PEM)
	cert, err := tls.X509KeyPair(pem, pem)
	if err != nil {
		return nil, fmt.Errorf("the certificate cannot be used: %w", err)
	}
	if cert.Leaf == nil {
		if cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			return nil, fmt.Errorf("the certificate cannot be read: %w", err)
		}
	}
	sum := sha256.Sum256(append([]byte(b.Owner+"\x00"), cert.Certificate[0]...))
	return &broughtOne{Brought: b, cert: &cert, file: hex.EncodeToString(sum[:]) + ".json"}, nil
}

// good reports whether a certificate is still to be used.
func (o *broughtOne) good(now time.Time) bool {
	return !now.Before(o.cert.Leaf.NotBefore) && now.Add(broughtLeft).Before(o.cert.Leaf.NotAfter)
}

// load reads the folder, the first time. Files that cannot be read are left out:
// their sites get certificates of the edge's own. The caller holds mu.
func (b *brought) load(storage string) {
	if storage == "" || b.dir != "" {
		return
	}
	b.dir, b.byFile, b.byName = filepath.Join(storage, "brought"), map[string]*broughtOne{}, map[string][]*broughtOne{}
	files, _ := filepath.Glob(filepath.Join(b.dir, "*.json"))
	for _, f := range files {
		body, err := os.ReadFile(f) //nolint:gosec // a file in the edge's own storage
		if err != nil {
			continue
		}
		var in edgeapi.Brought
		if json.Unmarshal(body, &in) != nil {
			continue
		}
		if o, err := parseBrought(in); err == nil {
			b.add(o)
		}
	}
}

func (b *brought) add(o *broughtOne) {
	b.byFile[o.file] = o
	for _, n := range o.cert.Leaf.DNSNames {
		n = strings.ToLower(n)
		b.byName[n] = append(b.byName[n], o)
	}
}

func (b *brought) drop(o *broughtOne) error {
	if err := os.Remove(filepath.Join(b.dir, o.file)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	delete(b.byFile, o.file)
	for _, n := range o.cert.Leaf.DNSNames {
		n = strings.ToLower(n)
		if b.byName[n] = slices.DeleteFunc(b.byName[n], func(x *broughtOne) bool { return x == o }); len(b.byName[n]) == 0 {
			delete(b.byName, n)
		}
	}
	return nil
}

// put keeps a certificate, and forgets those that ended.
func (b *brought) put(storage string, in edgeapi.Brought, now time.Time) error {
	o, err := parseBrought(in)
	if err != nil {
		return err
	}
	if !o.good(now) {
		return errors.New("the certificate ends within a week, or has ended")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.load(storage); b.dir == "" {
		return errors.New("the edge has no storage")
	}
	for _, old := range b.byFile {
		if !old.good(now) {
			if err := b.drop(old); err != nil {
				return err
			}
		}
	}
	if b.byFile[o.file] != nil {
		return nil
	}
	if len(b.byFile) >= maxBrought {
		return fmt.Errorf("there are %d such certificates already", maxBrought)
	}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(b.dir, o.file), ".new-*", in); err != nil {
		return err
	}
	b.add(o)
	return nil
}

// forget removes the certificates of an owner.
func (b *brought) forget(storage, owner string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load(storage)
	for _, o := range b.byFile {
		if o.Owner == owner {
			if err := b.drop(o); err != nil {
				return err
			}
		}
	}
	return nil
}

// find returns the certificate for a host that is good for the longest time, or
// nil.
func (b *brought) find(storage, host string, now time.Time) *tls.Certificate {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load(storage)
	var best *broughtOne
	for _, n := range []string{host, edgeapi.Above(host)} {
		for _, o := range b.byName[n] {
			if o.good(now) && o.cert.Leaf.VerifyHostname(host) == nil && (best == nil || o.cert.Leaf.NotAfter.After(best.cert.Leaf.NotAfter)) {
				best = o
			}
		}
	}
	if best == nil {
		return nil
	}
	return best.cert
}

// list has the brought certificates that are used, a line for each host in the
// table.
func (b *brought) list(storage string, has func(host string) bool, now time.Time) []edgeapi.Certificate {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load(storage)
	var out []edgeapi.Certificate
	for name, all := range b.byName {
		if !strings.HasPrefix(name, "*.") && !has(name) {
			continue
		}
		for _, o := range all {
			if o.good(now) {
				out = append(out, edgeapi.Certificate{Host: name, Issuer: cmp.Or(o.cert.Leaf.Issuer.CommonName, "another server"), NotAfter: o.cert.Leaf.NotAfter.UTC()})
			}
		}
	}
	return out
}

// Brought gives Caddy these certificates at a handshake, before it looks for
// others in its storage or gets one.
type Brought struct {
	app *App
}

// CaddyModule returns the Caddy module information.
func (*Brought) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "tls.get_certificate.innkeeper", New: func() caddy.Module { return new(Brought) }}
}

// Provision finds the app.
func (b *Brought) Provision(ctx caddy.Context) error {
	var err error
	b.app, err = app(ctx)
	return err
}

// GetCertificate implements certmagic.Manager. It returns none for a host that
// is no site: what is known of its certificate is nobody's business.
func (b *Brought) GetCertificate(_ context.Context, hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	host := strings.ToLower(strings.TrimSuffix(hello.ServerName, "."))
	if host == "" || !b.app.sh.table.Has(host) {
		return nil, nil
	}
	return b.app.sh.brought.find(b.app.Storage, host, time.Now()), nil
}

// Interface guards.
var (
	_ certmagic.Manager = (*Brought)(nil)
	_ caddy.Provisioner = (*Brought)(nil)
)
