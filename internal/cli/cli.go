// SPDX-License-Identifier: AGPL-3.0-only

// Package cli implements ik, the Innkeeper command-line tool.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	systemv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/system/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/system/v1/systemv1connect"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// DefaultServer is the control plane URL used when neither --server nor
// INNKEEPER_URL is set.
const DefaultServer = "http://127.0.0.1:8443"

const usage = `ik is the command-line tool for Innkeeper.

Usage:
  ik <command> [flags]

Commands:
  version   Print the version of ik and of the control plane
  cpmove    Look into cPanel account archives, offline
  whmcs     Look into a WHMCS database: the sums, and its form, offline
  help      Show this help

Run "ik <command> -h" for the flags of a command.
`

// Main runs ik with args (without the program name) and returns the exit code.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		return versionCmd(ctx, args[1:], stdout, stderr)
	case "cpmove":
		return cpmoveCmd(args[1:], stdout, stderr)
	case "whmcs":
		return whmcsCmd(args[1:], stdout, stderr)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "ik: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func versionCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ik version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	server := fs.String("server", serverFromEnv(), "control plane URL (default: $INNKEEPER_URL or "+DefaultServer+")")
	clientOnly := fs.Bool("client", false, "print only the version of ik")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	out := struct {
		Client      version.Info `json:"client"`
		Server      *serverInfo  `json:"server,omitempty"`
		ServerError string       `json:"server_error,omitempty"`
	}{Client: version.Get()}

	if !*clientOnly {
		res, err := getServerVersion(ctx, *server)
		if err != nil {
			out.ServerError = err.Error()
		} else {
			out.Server = &serverInfo{
				URL:       *server,
				Version:   res.GetVersion(),
				Commit:    res.GetCommit(),
				GoVersion: res.GetGoVersion(),
				Platform:  res.GetPlatform(),
			}
			if res.GetBuildTime() != nil {
				out.Server.BuildTime = res.GetBuildTime().AsTime()
			}
		}
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintln(stderr, "ik:", err)
			return 1
		}
	} else {
		fmt.Fprintf(stdout, "ik:     %s\n", out.Client)
		if out.Server != nil {
			fmt.Fprintf(stdout, "server: %s (%s, %s) at %s\n", out.Server.Version, out.Server.GoVersion, out.Server.Platform, out.Server.URL)
		}
	}
	if out.ServerError != "" {
		fmt.Fprintf(stderr, "ik: cannot reach the control plane at %s: %s\n", *server, out.ServerError)
		return 1
	}
	return 0
}

type serverInfo struct {
	URL       string    `json:"url"`
	Version   string    `json:"version"`
	Commit    string    `json:"commit,omitempty"`
	BuildTime time.Time `json:"build_time,omitzero"`
	GoVersion string    `json:"go_version"`
	Platform  string    `json:"platform"`
}

func serverFromEnv() string {
	if u := os.Getenv("INNKEEPER_URL"); u != "" {
		return u
	}
	return DefaultServer
}

func getServerVersion(ctx context.Context, server string) (*systemv1.GetVersionResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	httpClient := &http.Client{}
	client := systemv1connect.NewSystemServiceClient(
		connect.NewClient(connecthttp.NewTransport(httpClient, server+"/rpc")))
	return client.GetVersion(ctx, &systemv1.GetVersionRequest{})
}
