// SPDX-License-Identifier: AGPL-3.0-only

package brands_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestOurName: what customers read does not name the program that their host runs (ADR-0067, decision
// 16). These packages answer them. What they say to the staff alone stands here.
func TestOurName(t *testing.T) {
	toStaff := []string{
		"enter its addresses, at most %d: Innkeeper tells them of changes",
		"Innkeeper was put back from a backup. Look at the numbers of your bills first.",
		"Innkeeper cannot send emails yet.",
		"bills wait since Innkeeper was put back from a backup. Turn them on again first, under Bills → Renewals",
		"Innkeeper does not know why.",
		"The order %s was paid %d minutes ago, and its site is not there yet. %s\n\nInnkeeper goes on trying. The customer reads that it takes longer, and that you know of it. The orders: %s/console/sales/orders\n",
	}
	name := regexp.MustCompile(`\bInnkeeper\b`)
	files := 0
	for _, dir := range []string{"hosting", "shop", "customers", "identity", "leaving", "elsewhere", "migrate/landing", "billing/paper"} {
		err := filepath.WalkDir(filepath.Join("..", dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			files++
			set := token.NewFileSet()
			f, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				l, ok := n.(*ast.BasicLit)
				if !ok || l.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(l.Value)
				// Alone, it stands where nobody has said who the host is, or for the program that
				// wrote a file.
				if err != nil || s == "Innkeeper" || !name.MatchString(s) {
					return true
				}
				for _, ok := range toStaff {
					if s == ok {
						return true
					}
				}
				t.Errorf("%s: %q", set.Position(l.Pos()), s)
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Errorf("only %d files were read", files)
	}
}
