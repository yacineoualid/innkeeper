// SPDX-License-Identifier: AGPL-3.0-only

package oldserver

import "embed"

// Source has the files with what we say about old servers, for package said.
//
//go:embed cpanel.go list.go pack.go ssh.go switch.go words.go zones.go
var Source embed.FS
