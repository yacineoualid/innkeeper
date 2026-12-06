// SPDX-License-Identifier: AGPL-3.0-only

// Package version reports the version of the running Innkeeper binary.
//
// Release builds set Version, Commit and BuildTime with linker flags:
//
//	-X github.com/yacineoualid/innkeeper/internal/version.Version=0.1.0
//	-X github.com/yacineoualid/innkeeper/internal/version.Commit=<sha>
//	-X github.com/yacineoualid/innkeeper/internal/version.BuildTime=<RFC 3339>
//
// Development builds fall back to the version control data that the Go
// toolchain embeds.
package version

import (
	"runtime"
	"runtime/debug"
	"time"
)

// Set by linker flags in release builds.
var (
	Version   = "dev"
	Commit    = ""
	BuildTime = ""
)

// Info describes a build.
type Info struct {
	Version   string    `json:"version"`
	Commit    string    `json:"commit,omitempty"`
	BuildTime time.Time `json:"build_time,omitzero"`
	Modified  bool      `json:"modified,omitempty"`
	GoVersion string    `json:"go_version"`
	Platform  string    `json:"platform"`
}

// Get returns the build information of the running binary.
func Get() Info {
	info := Info{
		Version:   Version,
		Commit:    Commit,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
	if t, err := time.Parse(time.RFC3339, BuildTime); err == nil {
		info.BuildTime = t.UTC()
	}
	if info.Commit != "" {
		return info
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				info.Commit = s.Value
			case "vcs.time":
				if info.BuildTime.IsZero() {
					if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
						info.BuildTime = t.UTC()
					}
				}
			case "vcs.modified":
				info.Modified = s.Value == "true"
			}
		}
	}
	return info
}

// String returns a one-line description such as
// "0.1.0 (commit 1a2b3c4d, go1.27.4, linux/amd64)".
func (i Info) String() string {
	s := i.Version + " ("
	if i.Commit != "" {
		c := i.Commit
		if len(c) > 12 {
			c = c[:12]
		}
		s += "commit " + c
		if i.Modified {
			s += "-modified"
		}
		s += ", "
	}
	return s + i.GoVersion + ", " + i.Platform + ")"
}
