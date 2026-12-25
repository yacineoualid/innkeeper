// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"path"
	"strings"
)

// MaxPathRoutes is how many path routes a site may have.
const MaxPathRoutes = 20

// maxPrefix is the longest path prefix.
const maxPrefix = 256

// CheckPathPrefix says why a path route's prefix is not valid, or returns
// nil: it starts with a slash, is not the root, is a clean path, and holds
// printable ASCII only, without ?, #, % or a backslash. The edge checks the
// same (ADR-0025, decision 4).
func CheckPathPrefix(p string) error {
	if !strings.HasPrefix(p, "/") || p == "/" || len(p) > maxPrefix || path.Clean(p) != p {
		return errors.New("a path prefix is a path such as /api: it starts with a slash and does not end with one")
	}
	for _, c := range []byte(p) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte("?#%\\", c) >= 0 {
			return errors.New("a path prefix has letters, digits and the characters a URL path allows, without spaces, ?, #, % or \\")
		}
	}
	return nil
}
