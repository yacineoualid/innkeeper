// SPDX-License-Identifier: AGPL-3.0-only

// Command ik-sendmail is the sendmail of the projects' programs (ADR-0037).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"time"

	"github.com/yacineoualid/innkeeper/internal/sendmail"
)

// at is the mail server of this machine.
const at = "127.0.0.1:25"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "sendmail: %v\n", err)
		code := sendmail.Later
		if e := (sendmail.Error{}); errors.As(err, &e) {
			code = e.Code
		}
		os.Exit(code)
	}
}

func run() error {
	o, err := sendmail.Parse(os.Args[1:])
	if err != nil {
		return err
	}
	name := "nobody"
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	m, err := sendmail.Read(os.Stdin, o, name)
	if err != nil {
		return err
	}
	folder, _ := os.Getwd()
	if mark := sendmail.CopyOf(os.Getenv(sendmail.CopyVariable), folder); mark != "" {
		return sendmail.Hold(mark, m, time.Now())
	}
	return sendmail.Send(context.Background(), at, m)
}
