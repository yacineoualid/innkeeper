// SPDX-License-Identifier: Apache-2.0

// Package catalog holds the manifests and Compose files of Innkeeper's app
// catalogue (ADR-0027). README.md describes their format.
package catalog

import "embed"

// Files are the apps' folders.
//
//go:embed */*.yaml
var Files embed.FS
