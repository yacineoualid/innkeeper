// SPDX-License-Identifier: AGPL-3.0-only

package updater

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/updater/signature"
	"github.com/yacineoualid/innkeeper/internal/updater/signature/signaturetest"
)

// mirror has a signed release, as GitHub does.
type mirror struct {
	t         *testing.T
	authority *signaturetest.Authority
	files     map[string][]byte // by path
	status    map[string]int    // of paths that fail, once
	asked     []string
	config    Config
}

func newMirror(t *testing.T) *mirror {
	t.Helper()
	a, err := signaturetest.New()
	if err != nil {
		t.Fatal(err)
	}
	keys, err := a.Keys()
	if err != nil {
		t.Fatal(err)
	}
	m := &mirror{t: t, authority: a, files: map[string][]byte{}, status: map[string]int{}}
	m.config.Keys = filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(m.config.Keys, keys, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.asked = append(m.asked, r.URL.Path)
		if code := m.status[r.URL.Path]; code != 0 {
			delete(m.status, r.URL.Path)
			w.WriteHeader(code)
			return
		}
		b, ok := m.files[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	m.config.Releases = srv.URL + "/download/"
	return m
}

// release puts one there, signed for a tag.
func (m *mirror) release(v, tag string, names ...string) {
	m.t.Helper()
	var sums strings.Builder
	for _, n := range append(names, "install.sh", "release.json") {
		b := []byte(n + " of " + v)
		m.files["/download/v"+v+"/"+n] = b
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(b), n)
	}
	m.sign(v, tag, sums.String())
}

func (m *mirror) sign(v, tag, sums string) {
	m.t.Helper()
	b, err := m.authority.Sign(signaturetest.Workflow(tag), signaturetest.Issuer, []byte(sums))
	if err != nil {
		m.t.Fatal(err)
	}
	m.files["/download/v"+v+"/"+signature.Sums] = []byte(sums)
	m.files["/download/v"+v+"/"+signature.Bundle] = b
}

func (m *mirror) source() *Source {
	h := &Host{deb: true, arch: "amd64"}
	s := NewSource(m.config, m.t.TempDir(), h.PackageFile)
	s.retry = 0
	return s
}

var both = []string{agentPackage, corePackage}

func TestFetch(t *testing.T) {
	m := newMirror(t)
	const agentFile, coreFile = "innkeeper-agent_0.3.0~rc.1_amd64.deb", "innkeeper_0.3.0~rc.1_amd64.deb"
	m.release("0.3.0-rc.1", "v0.3.0-rc.1", agentFile, coreFile, "innkeeper-edge_0.3.0~rc.1_amd64.deb", "innkeeper_0.3.0~rc.1_arm64.deb", "innkeeper-0.3.0~rc.1.x86_64.rpm")
	m.status["/download/v0.3.0-rc.1/"+coreFile] = http.StatusBadGateway // once
	dir := filepath.Join(t.TempDir(), "0.3.0-rc.1")
	for range 2 {
		files, err := m.source().Fetch(t.Context(), "0.3.0-rc.1", dir, both)
		if err != nil || !slices.Equal(files, []string{agentFile, coreFile}) {
			t.Fatalf("%q, %v", files, err)
		}
	}
	var got []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if want := []string{"SHA256SUMS", "SHA256SUMS.sigstore.json", agentFile, coreFile, "install.sh", "release.json"}; !slices.Equal(got, want) {
		t.Errorf("the folder has %q, want %q", got, want)
	}
	if b, err := os.ReadFile(filepath.Join(dir, coreFile)); err != nil || string(b) != coreFile+" of 0.3.0-rc.1" {
		t.Errorf("%q, %v", b, err)
	}
	n := 0
	for _, p := range m.asked {
		if strings.HasSuffix(p, coreFile) {
			n++
		}
	}
	if n != 2 {
		t.Errorf("asked %d times for a file: once in vain, once with an answer, and not when it is there", n)
	}
}

func TestFetchRefuses(t *testing.T) {
	names := []string{"innkeeper-agent_0.3.0_amd64.deb", "innkeeper_0.3.0_amd64.deb"}
	for name, tt := range map[string]struct {
		change func(m *mirror)
		want   string
	}{
		"no release":           {func(m *mirror) { clear(m.files) }, "404 Not Found"},
		"no signature":         {func(m *mirror) { delete(m.files, "/download/v0.3.0/SHA256SUMS.sigstore.json") }, "404 Not Found"},
		"of another version":   {func(m *mirror) { m.release("0.3.0", "v0.2.9", names...) }, "not of Innkeeper's release workflow"},
		"of another authority": {func(m *mirror) { m.authority = newMirror(m.t).authority; m.release("0.3.0", "v0.3.0", names...) }, "not of Innkeeper's release workflow"},
		"other checksums":      {func(m *mirror) { m.files["/download/v0.3.0/SHA256SUMS"][0] ^= 1 }, "not of Innkeeper's release workflow"},
		"another package":      {func(m *mirror) { m.files["/download/v0.3.0/"+names[1]] = []byte("mine") }, "is not the file that was signed"},
		"another installer":    {func(m *mirror) { m.files["/download/v0.3.0/install.sh"] = []byte("mine") }, "is not the file that was signed"},
		"a package is missing": {func(m *mirror) { m.release("0.3.0", "v0.3.0", names[0]) }, "no file like innkeeper_"},
		"two of a kind":        {func(m *mirror) { m.release("0.3.0", "v0.3.0", append(names, "innkeeper_0.3.1_amd64.deb")...) }, "several files like"},
		"a path in the list":   {func(m *mirror) { m.sign("0.3.0", "v0.3.0", strings.Repeat("0", 64)+"  ../install.sh\n") }, "no file like"},
		"far too large":        {func(m *mirror) { m.files["/download/v0.3.0/SHA256SUMS"] = make([]byte, signature.MaxBytes+1) }, "far too large"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMirror(t)
			m.release("0.3.0", "v0.3.0", names...)
			tt.change(m)
			dir := t.TempDir()
			if _, err := m.source().Fetch(t.Context(), "0.3.0", dir, both); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want an error with %q", err, tt.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "SHA256SUMS")); err == nil {
				t.Error("the folder looks as if all of it was signed")
			}
		})
	}
}

func TestRedirectOutOfHTTPS(t *testing.T) {
	m := newMirror(t)
	srv := httptest.NewTLSServer(http.RedirectHandler(m.config.Releases, http.StatusFound))
	defer srv.Close()
	s := m.source()
	s.base, s.client.Transport = srv.URL, srv.Client().Transport
	if _, err := s.Fetch(t.Context(), "0.3.0", t.TempDir(), both); err == nil || !strings.Contains(err.Error(), "leaves HTTPS") {
		t.Errorf("got %v", err)
	}
	if len(m.asked) != 0 {
		t.Error("it went there")
	}
}

func TestReadConfig(t *testing.T) {
	dir, me := t.TempDir(), os.Getuid()
	name, keys := filepath.Join(dir, "update.json"), filepath.Join(dir, "keys.json")
	if c, err := ReadConfig(name, me); err != nil || c != (Config{}) {
		t.Errorf("none: %+v, %v", c, err)
	}
	write := func(name, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(name, mode); err != nil {
			t.Fatal(err)
		}
	}
	good := `{"releases": "https://mirror.example.com/download", "keys": "` + keys + `"}`
	write(keys, "{}", 0o644)
	write(name, good, 0o644)
	if c, err := ReadConfig(name, me); err != nil || c.Keys != keys || c.Releases != "https://mirror.example.com/download" {
		t.Errorf("%+v, %v", c, err)
	}
	if _, err := ReadConfig(name, me+1); err == nil {
		t.Error("it took somebody else's file")
	}
	write(keys, "{}", 0o666)
	if _, err := ReadConfig(name, me); err == nil {
		t.Error("it took keys that everybody can write")
	}
	write(keys, "{}", 0o644)
	write(name, good, 0o664)
	if _, err := ReadConfig(name, me); err == nil {
		t.Error("it took a file that a group can write")
	}
	write(name, `{"release": "https://mirror.example.com"}`, 0o644)
	if _, err := ReadConfig(name, me); err == nil {
		t.Error("it took a setting that there is not")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(name, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadConfig(link, me); err == nil {
		t.Error("it followed a link")
	}
}
