// SPDX-License-Identifier: AGPL-3.0-only

// Package said tells which of our own sentences a text for people is made of, without the names that are in it. A host
// who wants to tell us how a move went can so say what Innkeeper said, and nobody has to look for names in it
// (ADR-0072, decision 8): what comes out is never the text, but the sentence as it stands in our source.
package said

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Gap stands where a sentence has a name, a number or something else that is not ours.
const Gap = "…"

// Book has the sentences of some source files.
type Book struct {
	all []sentence

	mu   sync.Mutex
	seen map[string]string
}

type sentence struct {
	// parts are what is ours, with a gap between each two.
	parts []string
	// starts is what it begins with, up to the first gap, and own how many letters are not in a gap.
	starts string
	own    int
	form   *regexp.Regexp
}

var (
	verb = regexp.MustCompile(`%%|%[-+# 0]*[0-9]*(?:\.[0-9]+)?[a-zA-Z]`)
	gaps = regexp.MustCompile(`(?:` + Gap + `)+`)
	// end is that of a sentence. Names have dots as well, but no blank after them.
	end = regexp.MustCompile(`[.?!] `)
)

// minOwn is how many letters a sentence has to have of its own. With less, it would fit too much.
const minOwn = 8

// Read reads the sentences in the Go files of some folders, but for those of tests.
func Read(folders ...fs.FS) (*Book, error) {
	b := &Book{seen: map[string]string{}}
	known := map[string]bool{}
	for _, f := range folders {
		if err := b.read(f, known); err != nil {
			return nil, err
		}
	}
	// The one with the most of its own is the one that was meant.
	slices.SortStableFunc(b.all, func(a, c sentence) int { return cmp.Or(c.own-a.own, slices.Compare(a.parts, c.parts)) })
	return b, nil
}

func (b *Book) read(files fs.FS, known map[string]bool) error {
	names, err := fs.Glob(files, "*.go")
	if err != nil {
		return err
	}
	add := func(text string) {
		for _, s := range split(gaps.ReplaceAllString(text, Gap)) {
			if known[s] || !strings.Contains(s, " ") {
				continue
			}
			known[s] = true
			is := sentence{parts: strings.Split(s, Gap)}
			quoted := make([]string, len(is.parts))
			for i, p := range strings.Split(plain(s), Gap) {
				is.own += len(strings.TrimSpace(p))
				quoted[i] = regexp.QuoteMeta(p)
			}
			if is.own < minOwn {
				continue
			}
			is.starts, _, _ = strings.Cut(plain(s), Gap)
			is.form = regexp.MustCompile(`^(?s:` + strings.Join(quoted, `(.*)`) + `)$`)
			b.all = append(b.all, is)
		}
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("read the sentences in %s: %w", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ImportSpec:
				return false
			case *ast.BinaryExpr, *ast.BasicLit:
				if text, ok := textOf(n.(ast.Expr)); ok {
					add(text)
					return false
				}
			}
			return true
		})
	}
	return nil
}

// textOf is a text as it stands in the source, with gaps for all that is put into it.
func textOf(e ast.Expr) (text string, ok bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return verb.ReplaceAllStringFunc(s, func(v string) string {
			if v == "%%" {
				return "%"
			}
			return Gap
		}), err == nil
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		a, isA := textOf(e.X)
		b, isB := textOf(e.Y)
		if !isA && !isB {
			return "", false
		}
		if !isA {
			a = Gap
		}
		if !isB {
			b = Gap
		}
		return a + b, true
	}
	return "", false
}

// plain is a sentence without what comes from where it stands: errors begin small and have no full stop, until a page
// shows them.
func plain(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + strings.TrimSuffix(s[n:], ".")
}

// split cuts a text into its sentences.
func split(text string) []string {
	var out []string
	for text = strings.TrimSpace(text); text != ""; {
		at := end.FindStringIndex(text)
		if at == nil {
			return append(out, text)
		}
		out = append(out, text[:at[0]+1])
		text = strings.TrimSpace(text[at[1]:])
	}
	return out
}

// Of returns the sentences of ours that a text is made of, in their order, and how many others it has.
func (b *Book) Of(text string) (ours []string, others int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range split(text) {
		is, known := b.seen[s]
		if !known {
			is = b.one(s, 0)
			if len(b.seen) < maxSeen {
				b.seen[s] = is
			}
		}
		if is == "" {
			others++
		} else {
			ours = append(ours, is)
		}
	}
	return ours, others
}

// one is a sentence as it stands in our source, or nothing. A gap often has another sentence of ours in it, such as why
// something did not work.
func (b *Book) one(s string, deep int) string {
	s = plain(s)
	for _, o := range b.all {
		if !strings.HasPrefix(s, o.starts) {
			continue
		}
		had := o.form.FindStringSubmatch(s)
		if had == nil {
			continue
		}
		var out strings.Builder
		for i, p := range o.parts {
			if i > 0 {
				in := ""
				if deep < maxDeep {
					in = b.one(had[i], deep+1)
				}
				out.WriteString(cmp.Or(in, Gap))
			}
			out.WriteString(p)
		}
		return out.String()
	}
	return ""
}

// maxDeep is how many sentences can stand in each other.
const maxDeep = 4

// maxSeen is how many sentences are remembered.
const maxSeen = 50_000
