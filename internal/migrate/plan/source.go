// SPDX-License-Identifier: AGPL-3.0-only

package plan

import "embed"

// Source has the files with what the list says, for package said.
//
//go:embed again.go ftp.go jobs.go mail.go names.go plan.go zones.go
var Source embed.FS
