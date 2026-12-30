// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import "embed"

// Said has the files with what we say about archives that cannot be read, for package said.
//
//go:embed contents.go grants.go manifest.go parse.go read.go source.go
var Said embed.FS
