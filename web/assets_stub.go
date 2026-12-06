// SPDX-License-Identifier: AGPL-3.0-only

//go:build !webui

package web

import "io/fs"

// Assets returns nil and false: this binary was built without the web app.
func Assets() (fs.FS, bool) { return nil, false }
