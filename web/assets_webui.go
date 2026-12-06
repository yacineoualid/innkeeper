// SPDX-License-Identifier: AGPL-3.0-only

//go:build webui

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:app/dist
var dist embed.FS

// Assets returns the built web app and true.
func Assets() (fs.FS, bool) {
	sub, err := fs.Sub(dist, "app/dist")
	if err != nil {
		panic(err) // unreachable: the path is a constant that go:embed checked
	}
	return sub, true
}
