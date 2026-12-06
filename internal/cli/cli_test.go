// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/core"
)

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Main(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func controlPlane(t *testing.T) string {
	t.Helper()
	s, err := core.New(core.Config{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestVersion(t *testing.T) {
	url := controlPlane(t)
	code, out, errOut := run(t, "version", "--server", url)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if !strings.Contains(out, "ik:     dev") || !strings.Contains(out, "server: dev") {
		t.Errorf("stdout = %q", out)
	}
}

func TestVersionJSON(t *testing.T) {
	url := controlPlane(t)
	code, out, errOut := run(t, "version", "--json", "--server", url)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	var v struct {
		Client struct{ Version string }
		Server struct{ Version, URL string }
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	if v.Client.Version != "dev" || v.Server.Version != "dev" || v.Server.URL != url {
		t.Errorf("decoded %+v", v)
	}
}

func TestVersionUnreachable(t *testing.T) {
	code, out, errOut := run(t, "version", "--server", "http://127.0.0.1:1")
	if code != 1 || !strings.Contains(out, "ik:") || !strings.Contains(errOut, "cannot reach") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestVersionClientOnly(t *testing.T) {
	code, out, _ := run(t, "version", "--client", "--server", "http://127.0.0.1:1")
	if code != 0 || strings.Contains(out, "server") {
		t.Errorf("exit %d, stdout %q", code, out)
	}
}

func TestUsage(t *testing.T) {
	if code, _, errOut := run(t); code != 2 || !strings.Contains(errOut, "Usage:") {
		t.Errorf("no args: exit %d, stderr %q", code, errOut)
	}
	if code, out, _ := run(t, "help"); code != 0 || !strings.Contains(out, "Commands:") {
		t.Errorf("help: exit %d, stdout %q", code, out)
	}
	if code, _, errOut := run(t, "frobnicate"); code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Errorf("unknown: exit %d, stderr %q", code, errOut)
	}
}
