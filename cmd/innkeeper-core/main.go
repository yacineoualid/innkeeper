// SPDX-License-Identifier: AGPL-3.0-only

// Command innkeeper-core is the Innkeeper control plane. It serves the API
// and the web app.
package main

import (
	"os"

	"github.com/yacineoualid/innkeeper/internal/corecmd"
)

func main() { os.Exit(corecmd.Run(os.Args[1:], os.Stdout, os.Stderr)) }
