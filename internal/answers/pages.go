// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"cmp"
	"context"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/support/attach"
)

const (
	maxTitle = 150
	maxText  = 50_000
	maxSlug  = 80
	// maxPicture is what comes in one message of the API, as text.
	maxPicture = 5 << 19
	// pictureKept is for how long a picture is kept that no page has: somebody may still be writing.
	pictureKept = 24 * time.Hour
	// mostFound is how many pages a search returns, and mostWords how many words of it count.
	mostFound = 20
	mostWords = 30
	// beginning is how much of a page stands in a list.
	beginning = 160
)

var subjects = map[string]answersv1.PageSubject{
	"sites": answersv1.PageSubject_PAGE_SUBJECT_SITES, "email": answersv1.PageSubject_PAGE_SUBJECT_EMAIL, "domains": answersv1.PageSubject_PAGE_SUBJECT_DOMAINS,
	"data": answersv1.PageSubject_PAGE_SUBJECT_DATA, "bills": answersv1.PageSubject_PAGE_SUBJECT_BILLS, "account": answersv1.PageSubject_PAGE_SUBJECT_ACCOUNT,
	"other": answersv1.PageSubject_PAGE_SUBJECT_OTHER,
}

func subjectOf(s answersv1.PageSubject) string {
	for name, v := range subjects {
		if v == s {
			return name
		}
	}
	return ""
}

var (
	errNoPage  = connect.NewError(connect.CodeNotFound, "there is no such page")
	errNoDraft = connect.NewError(connect.CodeNotFound, "somebody has deleted this page")
)

func known(language string) bool { return language == "en" || language == "de" }

// readsAs is the language in which somebody reads.
func readsAs(language string) string {
	if known(language) {
		return language
	}
	return "en"
}

// isCustomer says whether somebody is signed in, and so reads what is for customers.
func isCustomer(ctx context.Context) bool {
	_, ok := auth.PrincipalFrom(ctx)
	return ok
}

// Words makes what the database looks for of what somebody wrote: each word, also as the beginning of a
// longer one, and pages that have some of them. It is empty if there is none.
func words(text string) string {
	all := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	all = slices.DeleteFunc(all, func(w string) bool { return len([]rune(w)) < 2 })
	if len(all) > mostWords {
		all = all[:mostWords]
	}
	for i := range all {
		all[i] += ":*"
	}
	return strings.Join(all, " | ")
}

var (
	picture = regexp.MustCompile(`!\[[^\]\n]*\]\([^)\n]*\)`)
	link    = regexp.MustCompile(`\[([^\]\n]*)\]\([^)\n]*\)`)
	marks   = regexp.MustCompile("[*`]+")
)

// begins is the first paragraph of a text, without marks and pictures.
func begins(text string) string {
	for part := range strings.SplitSeq(text, "\n\n") {
		part = strings.TrimSpace(picture.ReplaceAllString(part, ""))
		if part == "" || strings.HasPrefix(part, "#") || strings.HasPrefix(part, "```") {
			continue
		}
		part = marks.ReplaceAllString(link.ReplaceAllString(part, "$1"), "")
		r := []rune(strings.Join(strings.Fields(part), " "))
		if len(r) > beginning {
			short := string(r[:beginning-1])
			// Not in the middle of a word, unless that is all there is.
			if i := strings.LastIndexByte(short, ' '); i > 0 && r[beginning-1] != ' ' {
				short = short[:i]
			}
			return strings.TrimRight(short, " ,;:") + "…"
		}
		return string(r)
	}
	return ""
}

// ListHelpPages implements the HelpPageService. Nobody writes down what people look for.
func (s *Service) ListHelpPages(ctx context.Context, req *answersv1.ListHelpPagesRequest) (*answersv1.ListHelpPagesResponse, error) {
	out, q, language := &answersv1.ListHelpPagesResponse{Address: s.cfg.PublicURL}, s.store.Queries(), readsAs(req.GetLanguage())
	add := func(slug, language, subject, title, body string, customers bool) {
		out.Pages = append(out.Pages, &answersv1.PageInList{Slug: slug, Language: language, Subject: subjects[subject], Title: title, Begins: begins(body), CustomersOnly: customers})
	}
	if strings.TrimSpace(req.GetText()) == "" {
		rows, err := q.ListHelpPages(ctx, db.ListHelpPagesParams{BrandID: brands.Here(ctx).ID, Language: language, Customer: isCustomer(ctx)})
		if err != nil {
			return nil, s.fail(ctx, "list the help pages", err)
		}
		slices.SortFunc(rows, func(a, b db.ListHelpPagesRow) int {
			return cmp.Or(cmp.Compare(subjects[a.Subject], subjects[b.Subject]), strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)))
		})
		for _, r := range rows {
			add(r.Slug, r.Language, r.Subject, r.Title, r.Body, r.CustomersOnly)
		}
		return out, nil
	}
	w := words(req.GetText())
	if w == "" {
		return out, nil
	}
	rows, err := q.FindHelpPages(ctx, db.FindHelpPagesParams{BrandID: brands.Here(ctx).ID, Words: w, Language: language, Customer: isCustomer(ctx), Most: mostFound})
	if err != nil {
		return nil, s.fail(ctx, "look through the help pages", err)
	}
	for _, r := range rows {
		add(r.Slug, r.Language, r.Subject, r.Title, r.Body, r.CustomersOnly)
	}
	return out, nil
}

// Page is a help page as somebody reads it, with its address.
type Page struct{ Title, Address, Text string }

// FindPages returns the pages that fit some words, the best first, for a program that helps the staff.
// customer says that those are among them that only customers read. It does not count as reading.
func (s *Service) FindPages(ctx context.Context, text, language string, customer bool, most int) ([]Page, error) {
	w := words(text)
	if w == "" {
		return nil, nil
	}
	rows, err := s.store.Queries().FindHelpPages(ctx, db.FindHelpPagesParams{BrandID: brands.Here(ctx).ID, Words: w, Language: readsAs(language), Customer: customer, Most: int32(min(most, mostFound))}) //nolint:gosec // a few
	if err != nil {
		return nil, err
	}
	out := make([]Page, len(rows))
	for i, r := range rows {
		out[i] = Page{Title: r.Title, Address: brands.Address(ctx, s.cfg.PublicURL) + "/store/help/" + r.Slug, Text: picture.ReplaceAllString(r.Body, "")}
	}
	return out, nil
}

// ReadHelpPage implements the HelpPageService.
func (s *Service) ReadHelpPage(ctx context.Context, req *answersv1.ReadHelpPageRequest) (*answersv1.ReadHelpPageResponse, error) {
	r, err := s.store.Queries().ReadHelpPage(ctx, db.ReadHelpPageParams{BrandID: brands.Here(ctx).ID, Slug: req.GetSlug(), Language: readsAs(req.GetLanguage()), Customer: isCustomer(ctx)})
	if store.IsNotFound(err) {
		return nil, errNoPage
	}
	if err != nil {
		return nil, s.fail(ctx, "read a help page", err)
	}
	return &answersv1.ReadHelpPageResponse{
		Page: &answersv1.PageInList{Slug: r.Slug, Language: r.Language, Subject: subjects[r.Subject], Title: r.Title, Begins: begins(r.Body), CustomersOnly: r.CustomersOnly},
		Text: r.Body, ChangedAt: timestamppb.New(r.ChangedAt),
	}, nil
}

// SayWhetherItHelped implements the HelpPageService. Whoever says it very often is thanked, too, and not
// counted.
func (s *Service) SayWhetherItHelped(ctx context.Context, req *answersv1.SayWhetherItHelpedRequest) (*answersv1.SayWhetherItHelpedResponse, error) {
	if ok, _ := s.says.Allow(auth.PeerAddr(ctx)); ok {
		n, err := s.store.Queries().CountHelped(ctx, db.CountHelpedParams{BrandID: brands.Here(ctx).ID, Slug: req.GetSlug(), Language: req.GetLanguage(), ItHelped: req.GetHelped(), Customer: isCustomer(ctx)})
		if err != nil {
			return nil, s.fail(ctx, "count whether a page helped", err)
		}
		if n == 0 {
			return nil, errNoPage
		}
	}
	return &answersv1.SayWhetherItHelpedResponse{}, nil
}

func written(r db.GetWrittenPageRow) *answersv1.WrittenPage {
	m := &answersv1.WrittenPage{
		Id: r.ID.String(), ChangedAt: timestamppb.New(r.ChangedAt), AsBrought: r.AsBrought,
		Page:     &answersv1.PageInList{Slug: r.Slug, Language: r.Language, Subject: subjects[r.Subject], Title: r.Title, Begins: begins(r.Body), CustomersOnly: r.CustomersOnly},
		BrandIds: brands.Texts(r.Brands), Read: uint64(r.ReadCount), Helped: uint32(r.Helped), NotHelped: uint32(r.NotHelped), //nolint:gosec // they count up from 0
	}
	if r.PublishedAt != nil {
		m.PublishedAt = timestamppb.New(*r.PublishedAt)
	}
	return m
}

// ListWrittenPages implements the HelpEditorService.
func (s *Service) ListWrittenPages(ctx context.Context, _ *answersv1.ListWrittenPagesRequest) (*answersv1.ListWrittenPagesResponse, error) {
	rows, err := s.store.Queries().ListWrittenPages(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the help pages", err)
	}
	out := &answersv1.ListWrittenPagesResponse{}
	for _, r := range rows {
		out.Pages = append(out.Pages, written(db.GetWrittenPageRow(r)))
	}
	return out, nil
}

// ReadWrittenPage implements the HelpEditorService.
func (s *Service) ReadWrittenPage(ctx context.Context, req *answersv1.ReadWrittenPageRequest) (*answersv1.ReadWrittenPageResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoDraft
	}
	r, err := s.store.Queries().GetWrittenPage(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoDraft
	}
	if err != nil {
		return nil, s.fail(ctx, "read a help page", err)
	}
	return &answersv1.ReadWrittenPageResponse{Page: written(r), Text: r.Body}, nil
}

// slugOf makes a name for addresses of a title.
func slugOf(title string) string {
	title = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(strings.ToLower(title))
	parts := strings.FieldsFunc(title, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
	out := ""
	for _, p := range parts {
		if len(out)+len(p) >= maxSlug {
			break
		}
		out = strings.TrimPrefix(out+"-"+p, "-")
	}
	return cmp.Or(out, "page")
}

// SavePage implements the HelpEditorService.
func (s *Service) SavePage(ctx context.Context, req *answersv1.SavePageRequest) (*answersv1.SavePageResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	title, err := form.Line("a title", req.GetTitle(), 1, maxTitle)
	if err != nil {
		return nil, err
	}
	body, err := form.Paragraphs("the text", req.GetText(), maxText)
	if err != nil {
		return nil, err
	}
	subject := subjectOf(req.GetSubject())
	switch {
	case body == "":
		return nil, form.Invalid("write a text")
	case subject == "":
		return nil, form.Invalid("choose what the page is about")
	}
	out, now := &answersv1.SavePageResponse{Id: req.GetId()}, s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		of, err := brands.Chosen(ctx, q, req.GetBrandIds())
		if err != nil {
			return err
		}
		if req.GetId() != "" {
			id, err := uuid.Parse(req.GetId())
			if err != nil {
				return errNoDraft
			}
			r, err := q.ChangeHelpPage(ctx, db.ChangeHelpPageParams{ID: id, Subject: subject, Title: title, Body: body, CustomersOnly: req.GetCustomersOnly(), Now: now})
			if store.IsNotFound(err) {
				return errNoDraft
			}
			if err == nil {
				err = q.SetBrandsOfPage(ctx, db.SetBrandsOfPageParams{Slug: r.Slug, Brands: of})
			}
			if err != nil || r.PublishedAt == nil {
				return err
			}
			return by.Record(ctx, q, audit.ActionHelpPageChanged, "help_page", id, now, map[string]string{"page": r.Slug, "language": r.Language})
		}
		if !known(req.GetLanguage()) {
			return form.Invalid("choose a language")
		}
		slug := req.GetSlug()
		if slug == "" {
			if slug, err = freeSlug(ctx, q, title); err != nil {
				return err
			}
		} else if there, err := q.HelpPageThere(ctx, slug); err != nil {
			return err
		} else if !there {
			return errNoDraft
		}
		id, err := q.AddHelpPage(ctx, db.AddHelpPageParams{Slug: slug, Language: req.GetLanguage(), Subject: subject, Title: title, Body: body, CustomersOnly: req.GetCustomersOnly(), Brands: of, Now: now})
		if err != nil {
			return err
		}
		out.Id = id.String()
		return q.SetBrandsOfPage(ctx, db.SetBrandsOfPageParams{Slug: slug, Brands: of})
	})
	if store.IsUniqueViolation(err) {
		return nil, connect.NewError(connect.CodeAlreadyExists, "this page is there in this language already")
	}
	if err != nil {
		return nil, s.fail(ctx, "save a help page", err)
	}
	return out, nil
}

// freeSlug is a name for a new page that no other one has.
func freeSlug(ctx context.Context, q *db.Queries, title string) (string, error) {
	first := slugOf(title)
	for i, slug := 2, first; ; i++ {
		there, err := q.HelpPageThere(ctx, slug)
		if err != nil || !there {
			return slug, err
		}
		slug = first + "-" + strconv.Itoa(i)
	}
}

// PublishPage implements the HelpEditorService.
func (s *Service) PublishPage(ctx context.Context, req *answersv1.PublishPageRequest) (*answersv1.PublishPageResponse, error) {
	action, now := audit.ActionHelpPagePublished, s.cfg.Now()
	at := &now
	if !req.GetPublished() {
		action, at = audit.ActionHelpPageHidden, nil
	}
	err := s.change(ctx, req.GetId(), action, func(q *db.Queries, id uuid.UUID) (string, string, error) {
		r, err := q.PublishHelpPage(ctx, db.PublishHelpPageParams{ID: id, PublishedAt: at})
		return r.Slug, r.Language, err
	})
	if err != nil {
		return nil, s.fail(ctx, "publish a help page", err)
	}
	return &answersv1.PublishPageResponse{}, nil
}

// DeletePage implements the HelpEditorService.
func (s *Service) DeletePage(ctx context.Context, req *answersv1.DeletePageRequest) (*answersv1.DeletePageResponse, error) {
	err := s.change(ctx, req.GetId(), audit.ActionHelpPageDeleted, func(q *db.Queries, id uuid.UUID) (string, string, error) {
		r, err := q.DeleteHelpPage(ctx, id)
		return r.Slug, r.Language, err
	})
	if err != nil {
		return nil, s.fail(ctx, "delete a help page", err)
	}
	return &answersv1.DeletePageResponse{}, nil
}

// change does something to a page, and writes it to the audit log.
func (s *Service) change(ctx context.Context, rawID, action string, do func(q *db.Queries, id uuid.UUID) (slug, language string, err error)) error {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return err
	}
	id, err := uuid.Parse(rawID)
	if err != nil {
		return errNoDraft
	}
	return s.store.Tx(ctx, func(q *db.Queries) error {
		slug, language, err := do(q, id)
		if store.IsNotFound(err) {
			return errNoDraft
		}
		if err != nil {
			return err
		}
		return by.Record(ctx, q, action, "help_page", id, s.cfg.Now(), map[string]string{"page": slug, "language": language})
	})
}

// AddPagePicture implements the HelpEditorService.
func (s *Service) AddPagePicture(ctx context.Context, req *answersv1.AddPagePictureRequest) (*answersv1.AddPagePictureResponse, error) {
	if len(req.GetContent()) > maxPicture {
		return nil, form.Invalid("a picture can have 2.5 MB at most: make it smaller first")
	}
	drawn, kind, ok := attach.Picture(req.GetContent())
	if !ok {
		return nil, form.Invalid("this is no picture that can be shown: take a PNG, a JPEG, a GIF or a WebP")
	}
	q, now := s.store.Queries(), s.cfg.Now()
	if err := q.DeleteUnusedHelpPictures(ctx, now.Add(-pictureKept)); err != nil {
		return nil, s.fail(ctx, "delete pictures that no page has", err)
	}
	id, err := q.AddHelpPicture(ctx, db.AddHelpPictureParams{Kind: kind, Content: drawn, Now: now})
	if err != nil {
		return nil, s.fail(ctx, "keep a picture", err)
	}
	return &answersv1.AddPagePictureResponse{Id: id.String()}, nil
}

// servePicture serves a picture to those who may read a page that has it.
func (s *Service) servePicture(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p, ok := auth.PrincipalFrom(r.Context())
	i, err := s.store.Queries().GetHelpPicture(r.Context(), db.GetHelpPictureParams{BrandID: brands.Here(r.Context()).ID, ID: id, Customer: ok, Writes: ok && p.Can(auth.PermAnswersManage)})
	if store.IsNotFound(err) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.log.ErrorContext(r.Context(), "could not serve a picture of a help page", "error", err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", i.Kind)
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(i.Content)
}
