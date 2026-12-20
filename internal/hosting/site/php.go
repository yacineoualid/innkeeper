// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"fmt"
	"time"
)

// KindStatic, KindPHP and KindApp are the kinds of sites, as the database
// and the agent name them.
const (
	KindStatic = "static"
	KindPHP    = "php"
	// KindApp sends a site's requests to one of its project's web apps
	// (ADR-0025, decision 4).
	KindApp = "app"
)

// PHPVersion is a PHP version that sites can use (ADR-0021, D3 of the P1
// plan), from Ondřej Surý's packages on Ubuntu and Remi's on AlmaLinux.
type PHPVersion struct {
	Version string
	// SecurityUntil is the last day the PHP project fixes its security
	// problems: two years of active support and two of security fixes,
	// ending on 31 December, since 8.1 (php.net/supported-versions).
	SecurityUntil time.Time
}

// SecuritySupported reports whether the PHP project still fixes the
// version's security problems at now.
func (v PHPVersion) SecuritySupported(now time.Time) bool {
	return now.Before(v.SecurityUntil.AddDate(0, 0, 1))
}

func endOf(year int) time.Time { return time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC) }

// PHPVersions are the versions offered, newest first. 7.4 and 8.1 are for
// old sites only (ADR-0021, Q2); the panel marks every version past its
// security support.
var PHPVersions = []PHPVersion{
	{"8.6", endOf(2030)},
	{"8.5", endOf(2029)},
	{"8.4", endOf(2028)},
	{"8.3", endOf(2027)},
	{"8.2", endOf(2026)},
	{"8.1", endOf(2025)},
	{"7.4", time.Date(2022, time.November, 28, 0, 0, 0, 0, time.UTC)},
}

// DefaultPHPVersion is what new PHP sites get: the newest version that
// WordPress supports in full (ADR-0021, Q2). Check WordPress's PHP
// compatibility table before each release and move it with that table.
const DefaultPHPVersion = "8.4"

// FindPHPVersion returns a version offered, or false.
func FindPHPVersion(version string) (PHPVersion, bool) {
	for _, v := range PHPVersions {
		if v.Version == version {
			return v, true
		}
	}
	return PHPVersion{}, false
}

// PHPSettings are a site's php.ini settings that the panel offers
// (ADR-0021, Q3).
type PHPSettings struct {
	MemoryLimitMiB      int
	UploadMaxMiB        int
	MaxExecutionSeconds int
	DisplayErrors       bool
}

// DefaultPHPSettings are a new PHP site's settings.
var DefaultPHPSettings = PHPSettings{MemoryLimitMiB: 256, UploadMaxMiB: 64, MaxExecutionSeconds: 60}

// Check reports the first setting out of its range.
func (p PHPSettings) Check() error {
	switch {
	case p.MemoryLimitMiB < 32 || p.MemoryLimitMiB > 4096:
		return fmt.Errorf("the memory limit is %d MiB; use 32 to 4096 MiB", p.MemoryLimitMiB)
	case p.UploadMaxMiB < 1 || p.UploadMaxMiB > 2048:
		return fmt.Errorf("the upload size is %d MiB; use 1 to 2048 MiB", p.UploadMaxMiB)
	case p.MaxExecutionSeconds < 1 || p.MaxExecutionSeconds > 3600:
		return fmt.Errorf("the execution time is %d seconds; use 1 to 3600 seconds", p.MaxExecutionSeconds)
	}
	return nil
}

// ErrUnknownPHPVersion is returned for a version that is not offered.
var ErrUnknownPHPVersion = errors.New("this PHP version is not offered; choose one from the list")
