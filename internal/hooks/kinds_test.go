// SPDX-License-Identifier: AGPL-3.0-only

package hooks

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// TestKinds holds the list against the triggers that write what happens, and against the contract, which
// is what others read.
func TestKinds(t *testing.T) {
	st := storetest.New(t)
	var known []string
	for _, k := range Kinds() {
		known = append(known, k.ID)
		if len(k.About) < 10 || strings.HasSuffix(k.About, ".") {
			t.Errorf("%s says %q", k.ID, k.About)
		}
	}
	rows, err := st.Pool().Query(t.Context(), `SELECT DISTINCT p.prosrc FROM pg_proc p JOIN pg_trigger g ON g.tgfoid = p.oid WHERE p.prosrc LIKE '%happened(%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	written := []string{"backup.incomplete", "backup.failed"} // made of the state
	for rows.Next() {
		var source string
		if err := rows.Scan(&source); err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`'([a-z_]+\.[a-z_]+)'`).FindAllStringSubmatch(source, -1) {
			written = append(written, m[1])
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	contract, err := os.ReadFile("../../api/innkeeper/program/v1/hooks.proto")
	if err != nil {
		t.Fatal(err)
	}
	_, words, _ := strings.Cut(string(contract), `What happened, such as "bill.settled". There is:`)
	words, _, _ = strings.Cut(words, "string type = 2")
	said := regexp.MustCompile(`[a-z_]+\.[a-z_]+`).FindAllString(words, -1)
	if !slices.Equal(said, known) {
		t.Errorf("the contract has\n%v\nand not\n%v", said, known)
	}
	guide, err := os.ReadFile("../../docs/admin/webhooks.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range Kinds() {
		if !strings.Contains(string(guide), "| `"+k.ID+"` | "+k.About+" |") {
			t.Errorf("the guide does not have %s as it is", k.ID)
		}
	}
	slices.Sort(written)
	slices.Sort(known)
	if written = slices.Compact(written); !slices.Equal(written, known) {
		t.Errorf("the triggers write\n%v\nand the list has\n%v", written, known)
	}
}
