// SPDX-License-Identifier: AGPL-3.0-only

package moves

import "embed"

// source has the files with what we say about moves, for the report without names.
//
//go:embed bring.go broughtdomains.go compare.go keepup.go moves.go oldservers.go queue.go run.go stand.go switches.go switchfacts.go switchletter.go switchlooks.go switchsteps.go
var source embed.FS
