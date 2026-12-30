// SPDX-License-Identifier: AGPL-3.0-only

package said

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func book(t *testing.T, src string) *Book {
	t.Helper()
	b, err := Read(fstest.MapFS{
		"a.go":      {Data: []byte("package a\n" + src)},
		"a_test.go": {Data: []byte("package a\nvar x = \"only a test says this sentence.\"\n")},
		"notes.txt": {Data: []byte("not Go at all")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestOf: what comes back is what stands in the source, whatever was put into it.
func TestOf(t *testing.T) {
	b := book(t, `
import "the/name of/a package"

var texts = []string{
	"The database %s is larger than a project may be. Ask for a larger plan.",
	"The old server has no " + name() + " for " + name() + ", so it stays behind",
	"%d of %d files",
	"%s %s",
	"short %s",
	"It is 100%% full",
	"The mailbox %s has %d messages",
	"The mailbox %s has %d messages, and that is too many for %q",
	"mail/box",
	"visitors are not led on: %s",
	"by the panel's own way: %w; and by rules: %w",
	"the old server does not lead visitors of %s to this one",
	"%s: %s",
}
`)
	for text, want := range map[string]string{
		"The database ada_shop is larger than a project may be. Ask for a larger plan.": "The database … is larger than a project may be.|Ask for a larger plan.",
		"The old server has no zone for ada.example, so it stays behind":                "The old server has no … for …, so it stays behind",
		"The old server has no zone for ada.example. Mr Nobody, so it stays behind":     "+2",
		"3 of 4 files":                   "+1",
		"It is 100% full":                "It is 100% full",
		"The mailbox ada has 4 messages": "The mailbox … has … messages",
		"The mailbox ada has 4 messages, and that is too many for \"Ada. Lovelace\"": "The mailbox … has … messages, and that is too many for …+1",
		"The mailbox ada has 4 messages, and that is too many for \"Ada Lovelace\"":  "The mailbox … has … messages, and that is too many for …",
		"short of names":                  "+1",
		"Ada Lovelace":                    "+1",
		"only a test says this sentence.": "+1",
		"the/name of/a package":           "+1",
		"Visitors are not led on: by the panel's own way: the old server does not lead visitors of ada.example to this one; and by rules: Ada said no.": "visitors are not led on: by the panel's own way: the old server does not lead visitors of … to this one; and by rules: …",
		"Visitors are not led on: ada.example":                              "visitors are not led on: …",
		"The old server does not lead visitors of ada.example to this one.": "the old server does not lead visitors of … to this one",
		"mail/box": "+1",
		"":         "",
		"Ask for a larger plan. ada@example.com wrote this? The database x is larger than a project may be.": "Ask for a larger plan.|The database … is larger than a project may be.+1",
	} {
		for range 2 { // the second time, it remembers
			ours, others := b.Of(text)
			got := strings.Join(ours, "|")
			if others > 0 {
				got += "+" + string(rune('0'+others))
			}
			if got != want {
				t.Errorf("%q is %q, want %q", text, got, want)
			}
		}
	}
}

func TestReadWrong(t *testing.T) {
	if _, err := Read(fstest.MapFS{"a.go": {Data: []byte("this is no Go")}}); err == nil || !strings.Contains(err.Error(), "a.go") {
		t.Errorf("a file that is not Go: %v", err)
	}
}

func TestReport(t *testing.T) {
	r := NewReport("How it went", "0.4.0", time.Date(2026, 12, 30, 23, 30, 0, 0, time.FixedZone("", 3*3600)))
	r.Part("Counts")
	r.Counts(map[string]int{"Few": 1, "None": 0, "Many": 12, "As many": 12})
	r.Times("It took", []time.Duration{90 * time.Second, 1500 * time.Millisecond, 2 * time.Hour})
	r.Times("Nothing took", nil)
	r.Sizes("Accounts", []int64{0, 100 << 20, 100<<20 + 1, 5 << 30, 900 << 30})
	r.Sizes("None", nil)
	r.Said(book(t, `const a = "It stays behind: %s."; const b = "Nothing was found here."`), []string{"It stays behind: ada.example.", "Nothing was found here.", "It stays behind: b.example.", "Ada was here."})
	_, got, _ := strings.Cut(r.String(), "want to say.\n")
	want := `
## Counts

- As many: 12
- Many: 12
- Few: 1
- It took: 1m30s as a rule, 2h0m at most, of 3
- Accounts: up to 100 MB: 2, up to 1 GB: 1, up to 10 GB: 1, more than 100 GB: 1
- 2 ×: It stays behind: …
- 1 ×: Nothing was found here.
- 1 ×: something else, which has names in it or is not Innkeeper's
`
	if got != want {
		t.Errorf("the report is\n%s\nwant\n%s", got, want)
	}
	if head := r.String(); !strings.HasPrefix(head, "# How it went\n\nWritten by Innkeeper 0.4.0 on 2026-12-30.") {
		t.Errorf("it begins with %s", head)
	}
	if !slices.IsSortedFunc(sizes, func(a, b struct {
		most int64
		name string
	},
	) int {
		return int(min(max(a.most-b.most, -1), 1))
	}) {
		t.Error("the classes of sizes are not in their order")
	}
}
