// SPDX-License-Identifier: AGPL-3.0-only

// Package web gives Go code access to the built web app (web/app/dist).
//
// The files are embedded only when the binary is built with the "webui" build
// tag, after `pnpm --dir web build`. Without the tag, Assets reports that no
// web app is available, so `go build ./...` works on a fresh checkout.
package web
