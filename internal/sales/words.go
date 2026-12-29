// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"cmp"
	"context"
	"slices"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Products and the host's texts are written in the host's usual language, which is that of bills,
// and can be there in others, too (ADR-0051, decision 4).

var (
	languageNames = map[string]string{"en": "English", "de": "German"}

	errTwice = connect.NewError(connect.CodeInvalidArgument, "there are two texts in the same language")
)

// words are a name and a text in another language.
type words struct{ language, name, text string }

func parseWords(what, language, name, text string, mostName, most int) (words, error) {
	out := words{language: language}
	if !paper.Known(language) {
		return out, invalid("other languages are %s and %s for now", languageNames["en"], languageNames["de"])
	}
	in := " in " + languageNames[language]
	var err error
	if out.name, err = line("the name"+in, name, 1, mostName); err != nil {
		return out, err
	}
	out.text, err = paragraphs(what+in, text, most)
	return out, err
}

// UsualLanguage is a seller's, as set for bills.
func UsualLanguage(ctx context.Context, q *db.Queries, seller uuid.UUID) (string, error) {
	set, err := q.GetBillingSettings(ctx, seller)
	if store.IsNotFound(err) || err == nil && !paper.Known(set.Language) {
		return paper.Usual, nil
	}
	return set.Language, err
}

// languages are all, the usual one first.
func languages(usual string) []string {
	out := []string{usual}
	for _, l := range paper.Languages() {
		if l != usual {
			out = append(out, l)
		}
	}
	return out
}

// LanguageOf is the one that a customer reads: theirs, if they said so, or that of whoever sells to them.
// With uuid.Nil, it is for whoever is at the address of a brand.
func LanguageOf(ctx context.Context, q *db.Queries, customer uuid.UUID) (string, error) {
	row, err := q.GetBuyer(ctx, customer)
	if err != nil && !store.IsNotFound(err) {
		return "", err
	}
	if err == nil && paper.Known(row.Buyer.Language) {
		return row.Buyer.Language, nil
	}
	seller, err := sellers.IDOf(ctx, q, customer)
	if store.IsNotFound(err) {
		return paper.Usual, nil // somebody who is gone
	}
	if err != nil {
		return "", err
	}
	return UsualLanguage(ctx, q, seller)
}

// InWords are what products are called and say in a language. One that is not there has no
// other words in it.
type InWords map[uuid.UUID]db.ProductWord

// WordsIn reads them.
func WordsIn(ctx context.Context, q *db.Queries, language string) (InWords, error) {
	rows, err := q.ProductWordsIn(ctx, language)
	out := InWords{}
	for _, w := range rows {
		out[w.ProductID] = w
	}
	return out, err
}

// Name is what a product is called.
func (w InWords) Name(product uuid.UUID, usual string) string {
	if one, ok := w[product]; ok {
		return one.Name
	}
	return usual
}

// Description is what it says of itself. One that has a name in the language and nothing more
// says what it says otherwise.
func (w InWords) Description(product uuid.UUID, usual string) string {
	return cmp.Or(w[product].Description, usual)
}

func saveProductWords(ctx context.Context, q *db.Queries, product uuid.UUID, language string, all []words) error {
	if err := q.DeleteProductWords(ctx, product); err != nil {
		return err
	}
	for _, w := range all {
		if w.language == language {
			return invalid("the product is described in %s already: enter the other language beside it", languageNames[language])
		}
		if err := q.InsertProductWords(ctx, db.InsertProductWordsParams{ProductID: product, Language: w.language, Name: w.name, Description: w.text}); err != nil {
			return err
		}
	}
	return nil
}

func productWords(rows []db.ProductWord) []*salesv1.ProductWords {
	var out []*salesv1.ProductWords
	for _, w := range rows {
		out = append(out, &salesv1.ProductWords{Language: w.Language, Name: w.Name, Description: w.Description})
	}
	return out
}

// parseProductWords reads what a product is called in other languages.
func parseProductWords(in []*salesv1.ProductWords) ([]words, error) {
	var out []words
	for _, w := range in {
		one, err := parseWords("the description", w.GetLanguage(), w.GetName(), w.GetDescription(), maxProductName, maxDescription)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out, func(o words) bool { return o.language == one.language }) {
			return nil, errTwice
		}
		out = append(out, one)
	}
	return out, nil
}
