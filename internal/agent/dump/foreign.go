// SPDX-License-Identifier: AGPL-3.0-only

package dump

import (
	"bytes"
	"strings"
)

// Foreign is what came of a dump that another server's program wrote (ADR-0060,
// decision 10).
type Foreign struct {
	// Expected is how many tables the dump has, if it says so, and Tables how
	// many are there now.
	Expected, Tables int
	// Failed is how many statements failed, and Errors says why the first of
	// them did, without data.
	Failed int
	Errors []string
	// Cut says that the end of the dump is missing.
	Cut bool
}

// maxErrors is how many errors are told.
const maxErrors = 10

// Fail notes a statement that failed.
func (f *Foreign) Fail(why string) {
	f.Failed++
	if len(f.Errors) < maxErrors {
		f.Errors = append(f.Errors, why)
	}
}

// Lines tells of each line that is written to it, up to maxSaid bytes of it. A
// program may print statements of many MB.
type Lines struct {
	Tell func(string)
	line []byte
}

const maxSaid = 1000

func (l *Lines) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0; {
		part, after, whole := bytes.Cut(rest, []byte("\n"))
		l.line = append(l.line, part[:min(len(part), maxSaid-len(l.line))]...)
		if whole {
			l.Tell(strings.ToValidUTF8(string(l.line), "?"))
			l.line = l.line[:0]
		}
		rest = after
	}
	return len(p), nil
}
