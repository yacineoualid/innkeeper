// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import "embed"

// Source has the file with what we say if WHMCS does not answer as it should, for the report without names (package said).
//
//go:embed ask.go
var Source embed.FS
