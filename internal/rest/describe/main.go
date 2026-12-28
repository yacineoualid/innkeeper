// SPDX-License-Identifier: AGPL-3.0-only

// Command describe makes the OpenAPI document of the paths for programs (ADR-0057) out of the contract,
// which it reads as buf builds it: buf build -o - | describe > gen/openapi/innkeeper.json. With
// -against, it reads a document from before on its standard input, and says what is not there any more
// in the file that is named.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/yacineoualid/innkeeper/internal/rest/openapi"
)

func main() {
	now := flag.String("against", "", "compare this document with an older one on standard input")
	flag.Parse()
	if err := run(*now); err != nil {
		fmt.Fprintln(os.Stderr, "describe:", err)
		os.Exit(1)
	}
}

func run(now string) error {
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	if now != "" {
		b, err := os.ReadFile(now) //nolint:gosec // the caller's own file
		if err != nil {
			return err
		}
		gone, err := openapi.Gone(in, b)
		if err != nil {
			return err
		}
		for _, g := range gone {
			fmt.Fprintln(os.Stderr, g)
		}
		if len(gone) > 0 {
			return fmt.Errorf("%d things that programs may count on are gone (ADR-0057, decision 8)", len(gone))
		}
		return nil
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(in, &set); err != nil {
		return err
	}
	files, err := protodesc.NewFiles(&set)
	if err != nil {
		return err
	}
	d, err := openapi.Make(files)
	if err != nil {
		return err
	}
	out, err := d.Encode()
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(out)
	return err
}
