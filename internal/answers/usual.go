// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/google/uuid"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The pages that Innkeeper brings: one file for each language, whose name is the page's. Its first lines
// are "# Title" and "Subject: name". They speak of the panel, so whoever changes that looks here, too.
//
//go:embed usual
var usualFiles embed.FS

type usualText struct{ title, body string }

type usualPage struct {
	slug, subject string
	// By language.
	texts map[string]usualText
}

func usualPages() ([]usualPage, error) {
	var out []usualPage
	err := fs.WalkDir(usualFiles, "usual", func(at string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := usualFiles.ReadFile(at)
		if err != nil {
			return err
		}
		language, slug := path.Base(path.Dir(at)), strings.TrimSuffix(path.Base(at), ".md")
		title, rest, ok := strings.Cut(string(raw), "\n")
		subject, body, ok2 := strings.Cut(strings.TrimSpace(rest), "\n")
		title, ok3 := strings.CutPrefix(title, "# ")
		subject, ok4 := strings.CutPrefix(subject, "Subject: ")
		if _, known := subjects[subject]; !ok || !ok2 || !ok3 || !ok4 || !known {
			return fmt.Errorf("%s: it has to begin with a title and its subject", at)
		}
		i := slices.IndexFunc(out, func(p usualPage) bool { return p.slug == slug })
		if i < 0 {
			i, out = len(out), append(out, usualPage{slug: slug, subject: subject, texts: map[string]usualText{}})
		}
		out[i].texts[language] = usualText{strings.TrimSpace(title), strings.TrimSpace(body)}
		return nil
	})
	return out, err
}

// ListUsualPages implements the HelpEditorService.
func (s *Service) ListUsualPages(ctx context.Context, _ *answersv1.ListUsualPagesRequest) (*answersv1.ListUsualPagesResponse, error) {
	rows, err := s.store.Queries().ListWrittenPages(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the help pages", err)
	}
	out := &answersv1.ListUsualPagesResponse{}
	for _, p := range s.usual {
		m := &answersv1.UsualPage{Slug: p.slug, Subject: subjects[p.subject], Titles: map[string]string{}}
		for language, t := range p.texts {
			m.Titles[language] = t.title
		}
		for _, r := range rows {
			if r.Slug == p.slug {
				m.Taken = append(m.Taken, r.Language)
			}
		}
		out.Pages = append(out.Pages, m)
	}
	return out, nil
}

// TakeUsualPages implements the HelpEditorService. They are drafts: the host reads them first.
func (s *Service) TakeUsualPages(ctx context.Context, req *answersv1.TakeUsualPagesRequest) (*answersv1.TakeUsualPagesResponse, error) {
	out, now := &answersv1.TakeUsualPagesResponse{}, s.cfg.Now()
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		rows, err := q.ListWrittenPages(ctx)
		if err != nil {
			return err
		}
		for _, p := range s.usual {
			if !slices.Contains(req.GetSlugs(), p.slug) {
				continue
			}
			for language, t := range p.texts {
				if slices.ContainsFunc(rows, func(r db.ListWrittenPagesRow) bool { return r.Slug == p.slug && r.Language == language }) {
					continue
				}
				if _, err := q.AddHelpPage(ctx, db.AddHelpPageParams{Slug: p.slug, Language: language, Subject: p.subject, Title: t.title, Body: t.body, AsBrought: true, Brands: []uuid.UUID{}, Now: now}); err != nil {
					return err
				}
				out.Made++
			}
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "take over pages that Innkeeper brings", err)
	}
	return out, nil
}
