// SPDX-License-Identifier: AGPL-3.0-only

package bankfile

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"io"
	"strings"
	"time"

	"golang.org/x/text/encoding/charmap"
)

// document is a file of CAMT.052, .053 or .054. The names of the elements are the same in
// all versions, but where version 8 put something between, both places are here.
type document struct {
	XMLName    xml.Name    `xml:"Document"`
	Statements []statement `xml:"BkToCstmrStmt>Stmt"`
	Reports    []statement `xml:"BkToCstmrAcctRpt>Rpt"`
	Notices    []statement `xml:"BkToCstmrDbtCdtNtfctn>Ntfctn"`
}

type statement struct {
	IBAN    string  `xml:"Acct>Id>IBAN"`
	Other   string  `xml:"Acct>Id>Othr>Id"`
	Entries []entry `xml:"Ntry"`
}

type amountOf struct {
	Currency string `xml:"Ccy,attr"`
	Text     string `xml:",chardata"`
}

type entry struct {
	Amount    amountOf `xml:"Amt"`
	Kind      string   `xml:"CdtDbtInd"`
	Reversal  string   `xml:"RvslInd"`
	Status    status   `xml:"Sts"`
	Booked    dayOf    `xml:"BookgDt"`
	Valued    dayOf    `xml:"ValDt"`
	Reference string   `xml:"AcctSvcrRef"`
	About     string   `xml:"AddtlNtryInf"`
	Parts     []part   `xml:"NtryDtls>TxDtls"`
}

type status struct {
	Text string `xml:",chardata"`
	Code string `xml:"Cd"`
}

type dayOf struct {
	Day  string `xml:"Dt"`
	Time string `xml:"DtTm"`
}

func (d dayOf) time() (time.Time, bool) {
	text := cmp.Or(strings.TrimSpace(d.Day), strings.TrimSpace(d.Time))
	if len(text) < 10 {
		return time.Time{}, false
	}
	t, err := time.Parse(time.DateOnly, text[:10])
	return t, err == nil
}

type party struct {
	Name  string `xml:"Nm"`
	Inner string `xml:"Pty>Nm"`
}

type part struct {
	References struct {
		Bank    string `xml:"AcctSvcrRef"`
		EndToEn string `xml:"EndToEndId"`
		ID      string `xml:"TxId"`
	} `xml:"Refs"`
	Amount  amountOf `xml:"Amt"`
	Within  amountOf `xml:"AmtDtls>TxAmt>Amt"`
	Kind    string   `xml:"CdtDbtInd"`
	Payer   party    `xml:"RltdPties>Dbtr"`
	Account struct {
		IBAN  string `xml:"IBAN"`
		Other string `xml:"Othr>Id"`
	} `xml:"RltdPties>DbtrAcct>Id"`
	Texts      []string `xml:"RmtInf>Ustrd"`
	Structured []string `xml:"RmtInf>Strd>CdtrRefInf>Ref"`
	About      string   `xml:"AddtlTxInf"`
}

// letters reads files that are not in UTF-8. The standard wants that, and old programs write
// what they always wrote.
func letters(name string, r io.Reader) (io.Reader, error) {
	switch strings.ToLower(name) {
	case "utf-8", "utf8", "us-ascii", "ascii":
		return r, nil
	case "iso-8859-1", "latin1", "windows-1252":
		return charmap.Windows1252.NewDecoder().Reader(r), nil
	case "iso-8859-15":
		return charmap.ISO8859_15.NewDecoder().Reader(r), nil
	}
	return nil, wrong("it has letters in the way %.20q, which is not read here", name)
}

// XML reads a file in one of the CAMT formats.
func XML(content []byte) (File, error) {
	d := xml.NewDecoder(bytes.NewReader(content))
	d.CharsetReader = letters
	var doc document
	if err := d.Decode(&doc); err != nil {
		return File{}, wrong("this is no account statement in one of the CAMT formats: %v", err)
	}
	all := append(append(doc.Statements, doc.Reports...), doc.Notices...)
	if len(all) == 0 {
		return File{}, wrong("this is no account statement: CAMT.052, 053 and 054 are read")
	}
	out, seen := File{}, map[string]int{}
	for _, s := range all {
		account := strings.ReplaceAll(cmp.Or(strings.TrimSpace(s.IBAN), strings.TrimSpace(s.Other)), " ", "")
		if account != "" {
			out.Accounts = append(out.Accounts, account)
		}
		for _, e := range s.Entries {
			if err := out.camt(account, seen, e); err != nil {
				return File{}, err
			}
			if len(out.Entries) > most {
				return File{}, wrong("the file has more than %d payments", most)
			}
		}
	}
	return out, nil
}

// camt adds an entry of a statement, or each payment in one that stands for many.
func (f *File) camt(account string, seen map[string]int, e entry) error {
	state := cmp.Or(strings.TrimSpace(e.Status.Code), strings.TrimSpace(e.Status.Text))
	if strings.TrimSpace(e.Kind) != "CRDT" || strings.TrimSpace(e.Reversal) == "true" || state != "" && state != "BOOK" {
		f.Out++
		return nil
	}
	on, ok := e.Booked.time()
	if !ok {
		if on, ok = e.Valued.time(); !ok {
			return wrong("a payment of %.20s has no day", e.Amount.Text)
		}
	}
	whole, err := decimals(strings.TrimSpace(e.Amount.Text), e.Amount.Currency)
	if err != nil {
		return err
	}
	if len(e.Parts) == 0 {
		f.add(account, seen, Entry{On: on, Amount: whole, Text: line(e.About)}, e.Reference)
		return nil
	}
	var parts []Entry
	var ids []string
	sum := int64(0)
	for _, p := range e.Parts {
		one := Entry{
			On: on, Amount: whole, Payer: line(cmp.Or(p.Payer.Name, p.Payer.Inner)), PayerAccount: strings.ReplaceAll(line(cmp.Or(p.Account.IBAN, p.Account.Other)), " ", ""),
			Reference: line(strings.Join(p.Structured, " ")), Text: line(strings.Join(p.Texts, " ")),
		}
		if one.Text == "" && one.Reference == "" {
			one.Text = line(cmp.Or(p.About, e.About))
		}
		if kind := strings.TrimSpace(p.Kind); kind != "" && kind != "CRDT" {
			f.Out++
			continue
		}
		if a := p.Amount; len(e.Parts) > 1 {
			if strings.TrimSpace(a.Text) == "" {
				a = p.Within
			}
			one.Amount, err = decimals(strings.TrimSpace(a.Text), a.Currency)
			if err != nil || one.Amount.Currency() != whole.Currency() {
				// The bank does not say how much each was: then it is one payment, for people to
				// look at.
				f.add(account, seen, Entry{On: on, Amount: whole, Text: line(e.About)}, e.Reference)
				return nil //nolint:nilerr // see above
			}
			sum += one.Amount.Units()
		}
		parts, ids = append(parts, one), append(ids, cmp.Or(p.References.Bank, p.References.ID, p.References.EndToEn, e.Reference))
	}
	if len(e.Parts) > 1 && sum > whole.Units() {
		return wrong("the payments of %s on %s are more than their sum", whole, on.Format(time.DateOnly))
	}
	for i, p := range parts {
		f.add(account, seen, p, ids[i])
	}
	return nil
}
