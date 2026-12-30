// SPDX-License-Identifier: AGPL-3.0-only

package whmcs_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
)

// TestGuideHasEveryTable: the command in the guide takes the tables that are read, and no others.
func TestGuideHasEveryTable(t *testing.T) {
	b, err := os.ReadFile("../../../docs/admin/leaving-whmcs.md")
	if err != nil {
		t.Fatal(err)
	}
	_, command, _ := strings.Cut(string(b), "mysqldump ")
	command, _, _ = strings.Cut(command, "| gzip")
	var got []string
	for _, w := range strings.Fields(command) {
		if strings.HasPrefix(w, "tbl") {
			got = append(got, w)
		}
	}
	slices.Sort(got)
	if want := whmcs.Tables(); !slices.Equal(got, want) {
		t.Errorf("the guide takes\n%v, and read are\n%v", got, want)
	}
}
