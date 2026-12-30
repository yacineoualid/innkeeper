// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import "embed"

// source has the files with what we say about clients of another program, for the report without names.
//
//go:embed back.go bills.go cards.go facts.go letter.go look.go move.go names.go oldbilling.go pages.go read.go step.go word.go
var source embed.FS
