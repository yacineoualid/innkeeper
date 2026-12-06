// SPDX-License-Identifier: AGPL-3.0-only

package version

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestGetUsesLinkerValues(t *testing.T) {
	defer func(v, c, b string) { Version, Commit, BuildTime = v, c, b }(Version, Commit, BuildTime)
	Version, Commit, BuildTime = "1.2.3", "0123456789abcdef0123", "2026-12-06T10:00:00Z"

	info := Get()
	if info.Version != "1.2.3" || info.Commit != "0123456789abcdef0123" {
		t.Fatalf("Get() = %+v", info)
	}
	if want := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC); !info.BuildTime.Equal(want) {
		t.Errorf("BuildTime = %v, want %v", info.BuildTime, want)
	}
	if info.GoVersion != runtime.Version() {
		t.Errorf("GoVersion = %q", info.GoVersion)
	}
	if want := runtime.GOOS + "/" + runtime.GOARCH; info.Platform != want {
		t.Errorf("Platform = %q, want %q", info.Platform, want)
	}
	if s := info.String(); !strings.HasPrefix(s, "1.2.3 (commit 0123456789ab, ") {
		t.Errorf("String() = %q", s)
	}
}

func TestStringWithoutCommit(t *testing.T) {
	info := Info{Version: "dev", GoVersion: "go1.27.4", Platform: "linux/arm64"}
	if got, want := info.String(), "dev (go1.27.4, linux/arm64)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
