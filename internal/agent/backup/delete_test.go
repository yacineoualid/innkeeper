// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeleteRepositoryInADirectory(t *testing.T) {
	h := host(t)
	p := Place{Directory: "/srv/backups"}
	if _, err := h.DeleteRepository(t.Context(), p, testRepository, time.Second); err == nil || !strings.Contains(err.Error(), "that is not mounted") {
		t.Errorf("without the disk: %v", err)
	}
	if _, err := h.Try(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	other := strings.Replace(testRepository, testRepository[:1], "0", 1)
	outside := filepath.Join(h.Root, "etc/passwd")
	for _, name := range []string{testRepository + "/data/ab/x", testRepository + "/config", other + "/keys/k", "/../../../etc/passwd"} {
		full := filepath.Join(h.Root, "srv/backups/projects", name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // as on a server
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := filepath.Join(h.Root, "srv/backups/projects", testRepository)
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(at, keysFolder)); err != nil {
		t.Fatal(err)
	}
	for range 2 { // it may be asked again
		if more, err := h.DeleteRepository(t.Context(), p, testRepository, time.Second); err != nil || more {
			t.Errorf("more %v, %v", more, err)
		}
	}
	if _, err := os.Lstat(at); !os.IsNotExist(err) {
		t.Errorf("it is left: %v", err)
	}
	for _, name := range []string{outside, filepath.Join(h.Root, "srv/backups/projects", other, "keys/k"), filepath.Join(h.Root, "srv/backups", marker)} {
		if _, err := os.Stat(name); err != nil {
			t.Error(err)
		}
	}

	// Nothing else is taken for a repository.
	for _, id := range []string{"", "..", "../x", strings.ToUpper(testRepository)} {
		if _, err := h.DeleteRepository(t.Context(), p, id, time.Second); err == nil {
			t.Errorf("%q was deleted", id)
		}
	}
	if _, err := h.DeleteRepository(t.Context(), Place{Directory: "/home"}, testRepository, time.Second); err == nil {
		t.Error("in /home")
	}
	if err := os.Symlink(filepath.Join(h.Root, "srv/backups/projects", other), at); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DeleteRepository(t.Context(), p, testRepository, time.Second); err == nil {
		t.Error("through a link")
	}
}

func TestDeleteRepositoryInABucket(t *testing.T) {
	const top = "innkeeper/projects/" + testRepository + "/"
	fill := func() *storage {
		b := &storage{objects: map[string]string{top: "", top + "config": "x", top + "keys/k": "x", top + "snapshots/s": "x", "innkeeper/projects/other/keys/k": "x", "other": "x"}, page: 10, region: "eu-7"}
		for i := range 35 {
			b.objects[fmt.Sprintf("%sdata/00/%d", top, i)] = "x"
		}
		return b
	}
	run := func(b *storage, limit time.Duration) (bool, error) {
		srv := httptest.NewTLSServer(b)
		defer srv.Close()
		h := host(t)
		h.HTTP = srv.Client()
		return h.DeleteRepository(t.Context(), Place{S3: &S3{Endpoint: srv.URL, Bucket: "backups", KeyID: "AK1", Key: "secret"}}, testRepository, limit)
	}
	b := fill()
	if more, err := run(b, time.Minute); err != nil || more {
		t.Fatalf("more %v, %v", more, err)
	}
	if len(b.objects) != 2 || len(b.deleted) != 39 || b.deleted[0] != top+"keys/k" {
		t.Errorf("left %v, deleted %v", b.objects, b.deleted)
	}
	if more, err := run(b, time.Minute); err != nil || more {
		t.Errorf("again: more %v, %v", more, err)
	}

	// Without time, it says that there is more.
	b = fill()
	if more, err := run(b, -time.Second); err != nil || !more || len(b.objects) != 41 {
		t.Errorf("more %v, %v, left %d", more, err, len(b.objects))
	}

	b = fill()
	b.refuse = http.MethodDelete
	if _, err := run(b, time.Minute); err == nil || !strings.Contains(err.Error(), "a file cannot be deleted there: the access key may not do that in this bucket") {
		t.Errorf("refused: %v", err)
	}
	b = fill()
	b.refuse = http.MethodGet
	if _, err := run(b, time.Minute); err == nil || !strings.Contains(err.Error(), "cannot be listed: the access key may not do that") {
		t.Errorf("not listed: %v", err)
	}
	b = fill()
	b.objects[top+"../../../etc"] = "x"
	if _, err := run(b, time.Minute); err == nil || !strings.Contains(err.Error(), "not of the backups") {
		t.Errorf("a strange name: %v", err)
	}
}
