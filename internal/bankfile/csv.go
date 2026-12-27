// SPDX-License-Identifier: AGPL-3.0-only

package bankfile

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/yacineoualid/innkeeper/internal/money"
)

// Table is a file with columns, of which somebody has to know what they mean.
type Table struct {
	// Header is what the columns are called.
	Header []string
	Rows   [][]string
}

// Columns say which column of a table is what, counted from 1; 0 is none.
type Columns struct {
	Date, Amount, Payer, Account, Text int
	// Text2 is a second column with what the payer wrote.
	Text2 int
	// Kind is a column that says whether money came or went, where the amounts do not.
	Kind int
	// Currency is a column; without one, all is in the currency of the account.
	Currency int
	// MonthFirst reads 02/03/2027 as the third of February.
	MonthFirst bool
}

// asText reads a file in one of the ways in which banks write letters.
func asText(content []byte) string {
	switch {
	case bytes.HasPrefix(content, []byte{0xFF, 0xFE}), bytes.HasPrefix(content, []byte{0xFE, 0xFF}):
		little := content[0] == 0xFF
		units := make([]uint16, 0, len(content)/2)
		for i := 2; i+1 < len(content); i += 2 {
			if little {
				units = append(units, uint16(content[i])|uint16(content[i+1])<<8)
			} else {
				units = append(units, uint16(content[i])<<8|uint16(content[i+1]))
			}
		}
		return string(utf16.Decode(units))
	case utf8.Valid(content):
		return strings.TrimPrefix(string(content), "\uFEFF")
	}
	out, _ := charmap.Windows1252.NewDecoder().Bytes(content) // it has a letter for each byte
	return string(out)
}

// names are what banks call their columns, without signs and in small letters. The first
// that is there is taken.
var names = map[string][]string{
	"date": {
		"buchungstag", "buchungsdatum", "buchung", "booking date", "transaction date", "posting date", "posted date", "date posted", "completed date", "date completed utc", "date",
		"datum", "dato", "bokforingsdag", "bokforingsdatum", "boekdatum", "boekingsdatum", "date operation", "date de comptabilisation", "date comptable", "date d operation", "fecha", "fecha operacion", "data", "data operazione", "data contabile", "data ksiegowania", "valutadatum", "wertstellung", "value date",
	},
	"amount": {
		"betrag", "betrag eur", "betrag in eur", "umsatz", "umsatz in eur", "amount", "amount eur", "amount gbp", "amount usd", "amount chf", "paid in", "money in", "credit", "credit amount", "deposits", "deposit",
		"haben", "gutschrift", "gutschrift in chf", "bedrag", "bedrag eur", "montant", "montant eur", "credit euros", "importe", "importo", "belopp", "belop", "kwota", "kwota operacji", "iznos",
	},
	"payer": {
		"beguenstigter zahlungspflichtiger", "auftraggeber empfaenger", "name zahlungsbeteiligter", "zahlungspflichtige r", "auftraggeber", "zahlungspflichtiger", "auftraggeber beguenstigter", "payer", "payer name", "counterparty", "counterparty name", "counter party", "sender", "partner name", "partnername",
		"naam omschrijving", "naam tegenpartij", "tegenpartij", "nom", "contrepartie", "name", "avsandare", "motpart", "modpart",
	},
	"account": {
		"iban zahlungsbeteiligter", "kontonummer iban", "iban", "partner iban", "payer iban", "counterparty iban", "tegenrekening", "tegenrekening iban bban", "account number", "counterparty account", "kontonummer",
	},
	"text": {
		"verwendungszweck", "zahlungsreferenz", "payment reference", "reference", "transaction description", "description", "details", "memo", "narrative", "mededelingen", "omschrijving", "omschrijving 1", "libelle", "libelle operation", "communication", "concepto", "causale", "descrizione", "text", "tytul", "meddelande",
	},
	"kind":     {"soll haben", "s h", "soll haben kennzeichen", "credit debit", "debit credit", "cr dr", "dr cr", "af bij", "sens"},
	"currency": {"waehrung", "currency", "devise", "valuta", "munt", "muntsoort", "moneda", "divisa", "waluta", "ccy", "wahrung"},
}

var plainLetters = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "é", "e", "è", "e", "ê", "e", "à", "a", "ó", "o", "ç", "c", "å", "a", "ø", "o", "ł", "l", "ę", "e", "ą", "a", "ś", "s", "í", "i", "ñ", "n")

// plain is a name of a column without signs: "Beguenstigter/Zahlungspflichtiger" is
// "beguenstigter zahlungspflichtiger".
func plain(s string) string {
	s = plainLetters.Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(s, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) }), " ")
}

func column(header []string, what string) int {
	for _, name := range names[what] {
		for i, h := range header {
			if plain(h) == name || what != "kind" && plain(h) == strings.ReplaceAll(name, "oe", "o") {
				return i + 1
			}
		}
	}
	return 0
}

// guess says what the columns of a header are.
func guess(header []string) Columns {
	return Columns{
		Date: column(header, "date"), Amount: column(header, "amount"), Payer: column(header, "payer"), Account: column(header, "account"),
		Text: column(header, "text"), Kind: column(header, "kind"), Currency: column(header, "currency"),
	}
}

// known is how many of the columns somebody would need are there.
func (c Columns) known() int {
	n := 0
	for _, i := range []int{c.Date, c.Amount, c.Payer, c.Text} {
		if i > 0 {
			n++
		}
	}
	return n
}

// CSV reads a table, finds the row with the names of the columns, and guesses what each is.
// Some banks write other things before it.
func CSV(content []byte) (Table, Columns, error) {
	text := asText(content)
	if strings.ContainsRune(text, 0) {
		return Table{}, Columns{}, wrong("this is no table and no account statement")
	}
	var best Table
	var columns Columns
	for _, comma := range []rune{';', ',', '\t', '|'} {
		rows, err := split(text, comma)
		if err != nil {
			return Table{}, Columns{}, err
		}
		for i, r := range rows[:min(len(rows), 40)] {
			if len(r) < 2 {
				continue
			}
			c := guess(r)
			better := c.known() > columns.known() || c.known() == columns.known() && best.Header != nil && columns.known() == 0 && len(r) > len(best.Header)
			if best.Header == nil || better {
				best, columns = Table{Header: r, Rows: rows[i+1:]}, c
			}
		}
	}
	if best.Header == nil {
		return Table{}, Columns{}, wrong("this is no table: it has no columns")
	}
	if len(best.Rows) > most {
		return Table{}, Columns{}, wrong("the file has more than %d rows", most)
	}
	for i, h := range best.Header {
		best.Header[i] = line(h)
	}
	return best, columns, nil
}

func split(text string, comma rune) ([][]string, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.LazyQuotes, r.FieldsPerRecord, r.TrimLeadingSpace = comma, true, -1, true
	var out [][]string
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, wrong("the table cannot be read: %v", err)
		}
		out = append(out, row)
		if len(out) > most+100 {
			return nil, wrong("the file has more than %d rows", most)
		}
	}
}

func (t Table) cell(row []string, column int) string {
	if column < 1 || column > len(row) {
		return ""
	}
	return strings.TrimSpace(row[column-1])
}

// came are the words with which banks say that money came. All others mean that it went.
var came = []string{"h", "haben", "c", "cr", "crdt", "credit", "bij", "in", "kredit", "k", "+"}

// Entries reads the rows of a table. What has no currency of its own is in the account's.
func (t Table) Entries(c Columns, currency string) (File, error) {
	for _, n := range []int{c.Date, c.Amount} {
		if n < 1 || n > len(t.Header) {
			return File{}, wrong("say which columns have the day and the amount")
		}
	}
	var days, amounts []string
	for _, r := range t.Rows {
		days, amounts = append(days, t.cell(r, c.Date)), append(amounts, t.cell(r, c.Amount))
	}
	read, point := dayReader(days, c.MonthFirst), pointOf(amounts)
	out, seen := File{}, map[string]int{}
	for i, r := range t.Rows {
		if days[i] == "" && amounts[i] == "" || len(r) < 2 {
			continue // such as a sum at the end
		}
		on, ok := read(days[i])
		if amounts[i] == "" {
			if ok {
				out.Out++ // the bank has a column for each direction
			}
			continue
		}
		if !ok {
			if len(out.Entries)+out.Out > 0 && t.cell(r, c.Payer) == "" && t.cell(r, c.Text) == "" {
				continue // words at the end
			}
			return File{}, wrong("row %d: %.40q is no day", i+1, days[i])
		}
		cc := strings.ToUpper(t.cell(r, c.Currency))
		if cc == "" {
			cc = currency
		}
		text, below := number(amounts[i], point)
		a, err := decimals(text, cc)
		if err != nil {
			return File{}, wrong("row %d: %.40q is no amount in %.10s", i+1, amounts[i], cc)
		}
		if c.Kind > 0 && !slices.Contains(came, strings.ToLower(strings.Trim(t.cell(r, c.Kind), ". "))) || below || a.Units() == 0 {
			out.Out++
			continue
		}
		words := []string{t.cell(r, c.Text)}
		if c.Text2 > 0 {
			words = append(words, t.cell(r, c.Text2))
		}
		out.add("", seen, Entry{On: on, Amount: a, Payer: line(t.cell(r, c.Payer)), PayerAccount: strings.ReplaceAll(t.cell(r, c.Account), " ", ""), Text: line(words...)}, "")
	}
	return out, nil
}

// pointOf finds out which sign stands before the cents: what stands before the last one or
// two digits somewhere in the column.
func pointOf(amounts []string) byte {
	comma, dot := 0, 0
	for _, a := range amounts {
		a = strings.TrimRightFunc(a, func(c rune) bool { return !unicode.IsDigit(c) })
		at := strings.LastIndexAny(a, ".,")
		if at < 0 {
			continue
		}
		weight := 1
		if n := len(a) - at - 1; n == 3 {
			// Three digits may be thousands. If both signs are there, the last is the point.
			if !strings.ContainsAny(a[:at], ".,") || strings.IndexByte(a[:at], a[at]) >= 0 {
				continue
			}
		} else {
			weight = 10
		}
		if a[at] == ',' {
			comma += weight
		} else {
			dot += weight
		}
	}
	if comma > dot {
		return ','
	}
	return '.'
}

// number makes "-1.234,50 €" a "1234.50", and says that it is below zero.
func number(text string, point byte) (plain string, below bool) {
	var b strings.Builder
	for _, c := range text {
		switch {
		case c >= '0' && c <= '9':
			b.WriteRune(c)
		case c == rune(point):
			b.WriteByte('.')
		case c == '-' || c == '−' || c == '(':
			below = true
		}
	}
	return b.String(), below
}

// dayReader finds out how the days of a column are written. If nothing tells 02/03 from
// 03/02, monthFirst does.
func dayReader(days []string, monthFirst bool) func(string) (time.Time, bool) {
	first, second := false, false // a number above 12 is no month
	for _, d := range days {
		p := numbers(d)
		if len(p) >= 3 && len(p[0]) <= 2 {
			first, second = first || p[0] > "12" && len(p[0]) == 2, second || p[1] > "12" && len(p[1]) == 2
		}
	}
	if first != second {
		monthFirst = second
	}
	return func(d string) (time.Time, bool) {
		p := numbers(d)
		if len(p) == 1 && len(p[0]) == 8 { // 20270104
			p = []string{p[0][:4], p[0][4:6], p[0][6:]}
		}
		if len(p) < 3 {
			return byName(d)
		}
		y, m, day := p[0], p[1], p[2]
		if len(y) != 4 {
			day, m, y = p[0], p[1], p[2]
			if monthFirst && !strings.Contains(d, ".") {
				day, m = m, day
			}
			if len(y) == 2 {
				y = "20" + y
			}
		}
		t, err := time.Parse("2006-1-2", y+"-"+m+"-"+day)
		return t, err == nil
	}
}

func numbers(s string) []string {
	return strings.FieldsFunc(s, func(c rune) bool { return c < '0' || c > '9' })
}

// byName reads "4 Jan 2027".
func byName(s string) (time.Time, bool) {
	s = strings.NewReplacer("-", " ", ",", " ", "/", " ").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	for _, layout := range []string{"2 Jan 2006", "2 January 2006", "Jan 2 2006", "January 2 2006", "2 Jan 06"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// Known reports whether a currency is one.
func Known(currency string) bool {
	_, ok := money.CurrencyOf(currency)
	return ok
}
