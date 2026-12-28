// SPDX-License-Identifier: AGPL-3.0-only

package dump

import (
	"strconv"
	"strings"
	"testing"
)

func TestLines(t *testing.T) {
	var told []string
	l := &Lines{Tell: func(s string) { told = append(told, s) }}
	for _, p := range []string{"one\ntwo ", strings.Repeat("x", 5000), "\n", "\n\xff", "\nno end"} {
		if n, err := l.Write([]byte(p)); n != len(p) || err != nil {
			t.Fatal(n, err)
		}
	}
	if len(told) != 4 || told[0] != "one" || len(told[1]) != maxSaid || told[2] != "" || told[3] != "?" {
		t.Errorf("told %.40q", told)
	}
}

func TestFail(t *testing.T) {
	var f Foreign
	for i := range 50 {
		f.Fail(strconv.Itoa(i))
	}
	if f.Failed != 50 || len(f.Errors) != maxErrors || f.Errors[9] != "9" {
		t.Errorf("%+v", f)
	}
}
