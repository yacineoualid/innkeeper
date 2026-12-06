// SPDX-License-Identifier: AGPL-3.0-only

package logging

import (
	"bytes"
	"strings"
	"testing"
)

func TestNew(t *testing.T) {
	var buf bytes.Buffer
	log, err := New(&buf, "warn", "json")
	if err != nil {
		t.Fatal(err)
	}
	log.Info("hidden")
	log.Warn("shown", "k", "v")
	if out := buf.String(); strings.Contains(out, "hidden") || !strings.Contains(out, `"msg":"shown"`) {
		t.Errorf("output = %q", out)
	}
	if _, err := New(&buf, "loud", "text"); err == nil {
		t.Error("New accepted an invalid level")
	}
	if _, err := New(&buf, "info", "xml"); err == nil {
		t.Error("New accepted an invalid format")
	}
}
