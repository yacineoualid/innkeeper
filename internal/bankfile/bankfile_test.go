// SPDX-License-Identifier: AGPL-3.0-only

package bankfile_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"

	"github.com/yacineoualid/innkeeper/internal/bankfile"
)

func short(e bankfile.Entry) string {
	return fmt.Sprintf("%s %s|%s|%s|%s|%s", e.On.Format(time.DateOnly), e.Amount, e.Payer, e.PayerAccount, e.Reference, e.Text)
}

func check(t *testing.T, name string, f bankfile.File, out int, want ...string) {
	t.Helper()
	var got []string
	for _, e := range f.Entries {
		got = append(got, short(e))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || f.Out != out {
		t.Errorf("%s: %d are out, and in are\n%s\nwant %d, and\n%s", name, f.Out, strings.Join(got, "\n"), out, strings.Join(want, "\n"))
	}
}

// camt053 is a statement of version 2, as most banks give it, with what is in the way: money
// that went, an entry that is not booked, one that was taken back, and one for many.
const camt053 = `<?xml version="1.0" encoding="UTF-8"?>
<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.02"><BkToCstmrStmt><Stmt><Acct><Id><IBAN>DE89370400440532013000</IBAN></Id></Acct>
<Ntry><Amt Ccy="EUR">147.80</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts>BOOK</Sts><BookgDt><Dt>2027-01-08</Dt></BookgDt><AcctSvcrRef>R1</AcctSvcrRef><NtryDtls><TxDtls><Refs><EndToEndId>NOTPROVIDED</EndToEndId></Refs>
 <RltdPties><Dbtr><Nm>Anna Example</Nm></Dbtr><DbtrAcct><Id><IBAN>DE02120300000000202051</IBAN></Id></DbtrAcct></RltdPties><RmtInf><Ustrd>Rechnung INV-2027-</Ustrd><Ustrd>0001, danke</Ustrd></RmtInf></TxDtls></NtryDtls></Ntry>
<Ntry><Amt Ccy="EUR">20.00</Amt><CdtDbtInd>DBIT</CdtDbtInd><Sts>BOOK</Sts><BookgDt><Dt>2027-01-08</Dt></BookgDt></Ntry>
<Ntry><Amt Ccy="EUR">20.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><RvslInd>true</RvslInd><Sts>BOOK</Sts><BookgDt><Dt>2027-01-08</Dt></BookgDt></Ntry>
<Ntry><Amt Ccy="EUR">20.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts>PDNG</Sts><BookgDt><Dt>2027-01-08</Dt></BookgDt></Ntry>
<Ntry><Amt Ccy="EUR">30</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts>BOOK</Sts><BookgDt><DtTm>2027-01-09T10:00:00+01:00</DtTm></BookgDt><NtryDtls>
 <TxDtls><AmtDtls><TxAmt><Amt Ccy="EUR">10.00</Amt></TxAmt></AmtDtls><RltdPties><Dbtr><Nm>A</Nm></Dbtr></RltdPties></TxDtls><TxDtls><AmtDtls><TxAmt><Amt Ccy="EUR">20.00</Amt></TxAmt></AmtDtls><RltdPties><Dbtr><Nm>B</Nm></Dbtr></RltdPties></TxDtls></NtryDtls></Ntry>
<Ntry><Amt Ccy="EUR">40.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts>BOOK</Sts><BookgDt><Dt>2027-01-09</Dt></BookgDt><AddtlNtryInf>Sammler</AddtlNtryInf><NtryDtls><TxDtls/><TxDtls/></NtryDtls></Ntry>
</Stmt></BkToCstmrStmt></Document>`

func TestXML(t *testing.T) {
	f, err := bankfile.XML([]byte(camt053))
	if err != nil {
		t.Fatal(err)
	}
	check(t, "version 2", f, 3,
		"2027-01-08 147.80 EUR|Anna Example|DE02120300000000202051||Rechnung INV-2027- 0001, danke",
		"2027-01-09 10.00 EUR|A|||", "2027-01-09 20.00 EUR|B|||", "2027-01-09 40.00 EUR||||Sammler")
	if len(f.Accounts) != 1 || f.Accounts[0] != "DE89370400440532013000" {
		t.Errorf("it is about %v", f.Accounts)
	}

	// Version 8 has more between the elements. This one is of the same day, in CAMT.052.
	f, err = bankfile.XML([]byte(`<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.052.001.08"><BkToCstmrAcctRpt><Rpt><Acct><Id><Othr><Id>123</Id></Othr></Id></Acct>
<Ntry><Amt Ccy="CHF">12.5</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts><Cd>BOOK</Cd></Sts><ValDt><Dt>2027-01-08</Dt></ValDt><NtryDtls><TxDtls><Amt Ccy="CHF">12.5</Amt><CdtDbtInd>CRDT</CdtDbtInd>
<RltdPties><Dbtr><Pty><Nm>Beat</Nm></Pty></Dbtr><DbtrAcct><Id><Othr><Id>99 88</Id></Othr></Id></DbtrAcct></RltdPties><RmtInf><Strd><CdtrRefInf><Ref>RF64 INV2 0270 001</Ref></CdtrRefInf></Strd></RmtInf></TxDtls></NtryDtls></Ntry></Rpt></BkToCstmrAcctRpt></Document>`))
	if err != nil {
		t.Fatal(err)
	}
	check(t, "version 8", f, 0, "2027-01-08 12.50 CHF|Beat|9988|RF64 INV2 0270 001|")

	old, _ := charmap.Windows1252.NewEncoder().String(strings.Replace(strings.Replace(camt053, "UTF-8", "ISO-8859-1", 1), "Anna Example", "Jörg", 1))
	if f, err = bankfile.XML([]byte(old)); err != nil || f.Entries[0].Payer != "Jörg" {
		t.Errorf("in the letters of before, it is %v (%v)", f.Entries, err)
	}

	for name, bad := range map[string]string{
		"other letters": strings.Replace(camt053, "UTF-8", "KOI8-R", 1),
		"nothing":       "<", "another file": "<html><body/></html>", "an invoice": `<Document><Other/></Document>`,
		"no day":        `<Document><BkToCstmrStmt><Stmt><Ntry><Amt Ccy="EUR">1</Amt><CdtDbtInd>CRDT</CdtDbtInd></Ntry></Stmt></BkToCstmrStmt></Document>`,
		"half a cent":   `<Document><BkToCstmrStmt><Stmt><Ntry><Amt Ccy="EUR">1.005</Amt><CdtDbtInd>CRDT</CdtDbtInd><BookgDt><Dt>2027-01-08</Dt></BookgDt></Ntry></Stmt></BkToCstmrStmt></Document>`,
		"no currency":   `<Document><BkToCstmrStmt><Stmt><Ntry><Amt>1</Amt><CdtDbtInd>CRDT</CdtDbtInd><BookgDt><Dt>2027-01-08</Dt></BookgDt></Ntry></Stmt></BkToCstmrStmt></Document>`,
		"parts of more": strings.Replace(camt053, `<Amt Ccy="EUR">20.00</Amt></TxAmt>`, `<Amt Ccy="EUR">20.01</Amt></TxAmt>`, 1),
	} {
		if _, err := bankfile.XML([]byte(bad)); !bankfile.IsError(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestKeys: the same payment is known again in another file, and two of the same are two.
func TestKeys(t *testing.T) {
	first, _ := bankfile.XML([]byte(camt053))
	again, _ := bankfile.XML([]byte(camt053))
	seen := map[string]bool{}
	for i, e := range first.Entries {
		if again.Entries[i].Key != e.Key || seen[e.Key] {
			t.Errorf("the key of %s is %s, and then %s", short(e), e.Key, again.Entries[i].Key)
		}
		seen[e.Key] = true
	}
	table := "Date,Amount,Name,Reference\n2027-01-04,5.00,Anna,x\n2027-01-04,5.00,Anna,x\n"
	read := func(text string) []bankfile.Entry {
		tab, c, err := bankfile.CSV([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		f, err := tab.Entries(c, "EUR")
		if err != nil {
			t.Fatal(err)
		}
		return f.Entries
	}
	two, three := read(table), read(table+"2027-01-05,5.00,Anna,x\n")
	if len(two) != 2 || two[0].Key == two[1].Key || three[0].Key != two[0].Key || three[1].Key != two[1].Key || three[2].Key == two[0].Key {
		t.Errorf("the keys are %v and %v", two, three)
	}
}

func TestCSV(t *testing.T) {
	latin, _ := charmap.Windows1252.NewEncoder().String("\"Buchungstag\";\"Beguenstigter/Zahlungspflichtiger\";\"Kontonummer/IBAN\";\"Verwendungszweck\";\"Betrag\";\"Waehrung\"\n\"04.01.27\";\"Jörg Müller\";\"DE02120300000000202051\";\"RF64INV20270001\";\"1.147,80\";\"EUR\"\n\"05.01.27\";\"Strom\";\"\";\"\";\"-20,00\";\"EUR\"\n")
	wide := utf16.Encode([]rune("Date\tAmount\tDescription\n2027-01-04\t5\tcafé\n"))
	utf := []byte{0xFF, 0xFE}
	for _, u := range wide {
		utf = append(utf, byte(u), byte(u>>8))
	}
	for _, tc := range []struct {
		name, file string
		month      bool
		out        int
		want       []string
	}{
		{"a savings bank in Germany, in the letters of Windows", latin, false, 1, []string{"2027-01-04 1147.80 EUR|Jörg Müller|DE02120300000000202051||RF64INV20270001"}},
		{"with words before the table", "\"Girokonto\";\"DE89370400440532013000\"\n\"Zeitraum:\";\"01.01.2027 - 31.01.2027\"\n\"\"\n\"Buchungsdatum\";\"Wertstellung\";\"Status\";\"Zahlungspflichtige*r\";\"Zahlungsempfänger*in\";\"Verwendungszweck\";\"Umsatztyp\";\"IBAN\";\"Betrag (€)\"\n\"04.01.27\";\"04.01.27\";\"Gebucht\";\"Anna\";\"Ada\";\"INV-1\";\"Eingang\";\"DE02\";\"5\"\n", false, 0, []string{"2027-01-04 5.00 EUR|Anna|DE02||INV-1"}},
		{"a word for the direction, in the Netherlands", "\"Datum\",\"Naam / Omschrijving\",\"Rekening\",\"Tegenrekening\",\"Code\",\"Af Bij\",\"Bedrag (EUR)\",\"Mededelingen\"\n\"20270104\",\"A Jansen\",\"NL1\",\"NL2\",\"OV\",\"Bij\",\"12,34\",\"factuur 7\"\n\"20270105\",\"Winkel\",\"NL1\",\"\",\"BA\",\"Af\",\"9,00\",\"\"\n", false, 1, []string{"2027-01-04 12.34 EUR|A Jansen|NL2||factuur 7"}},
		{"a column for each direction, in Britain", "Date,Description,Money out,Money in,Balance\n04/01/2027,ANNA EXAMPLE INV-1,,\"1,234.56\",9\n13/01/2027,Shop,5.00,,4\n", true, 1, []string{"2027-01-04 1234.56 EUR||||ANNA EXAMPLE INV-1"}},
		{"the month first", "Posting Date,Description,Amount\n01/04/2027,ACME,\"$1,000.00\"\n01/13/2027,Shop,($5.00)\n", false, 1, []string{"2027-01-04 1000.00 EUR||||ACME"}},
		{"nothing says which is the month", "Posting Date,Description,Amount\n01/04/2027,ACME,3.5\n", true, 0, []string{"2027-01-04 3.50 EUR||||ACME"}},
		{"and in Europe", "Date,Description,Amount\n01/04/2027,ACME,3.5\n", false, 0, []string{"2027-04-01 3.50 EUR||||ACME"}},
		{"thousands, and no cents", "Date;Text;Amount\n4 Jan 2027;a;1.000\n4 Jan 2027;b;2.500\n4 Jan 2027;c;7,5\n", false, 0, []string{"2027-01-04 1000.00 EUR||||a", "2027-01-04 2500.00 EUR||||b", "2027-01-04 7.50 EUR||||c"}},
		{"in two bytes for each letter", string(utf), false, 0, []string{"2027-01-04 5.00 EUR||||café"}},
		{"words at the end", "Date;Text;Amount\n2027-01-04;a;1,00\nEnd of the list;;\n", false, 0, []string{"2027-01-04 1.00 EUR||||a"}},
	} {
		tab, c, err := bankfile.CSV([]byte(tc.file))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		c.MonthFirst = tc.month
		f, err := tab.Entries(c, "EUR")
		if err != nil {
			t.Errorf("%s: %v (%+v)", tc.name, err, c)
			continue
		}
		check(t, tc.name, f, tc.out, tc.want...)
	}

	// One that nobody knows is asked about.
	tab, c, err := bankfile.CSV([]byte("Wann,Wieviel,Wer\n2027-01-04,5,Anna\n"))
	if err != nil || c.Date != 0 || len(tab.Header) != 3 {
		t.Fatalf("it is %v, %+v, %v", tab, c, err)
	}
	if _, err := tab.Entries(c, "EUR"); !bankfile.IsError(err) {
		t.Errorf("without its columns: %v", err)
	}
	f, err := tab.Entries(bankfile.Columns{Date: 1, Amount: 2, Payer: 3}, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	check(t, "with what somebody said", f, 0, "2027-01-04 5.00 EUR|Anna|||")
	for name, bad := range map[string]string{"nothing": "", "words": "Hello", "a picture": "\x89PNG\x00\x00,\x00"} {
		if _, _, err := bankfile.CSV([]byte(bad)); !bankfile.IsError(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	tab, c, _ = bankfile.CSV([]byte("Date,Amount\nsoon,5\n"))
	if _, err := tab.Entries(c, "EUR"); !bankfile.IsError(err) || !strings.Contains(err.Error(), "row 1") {
		t.Errorf("a day that is none: %v", err)
	}
}

func TestUnpack(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range []string{"a.xml", "__MACOSX/a.xml", "b.xml"} {
		w, _ := z.Create(name)
		_, _ = w.Write([]byte(camt053))
	}
	_ = z.Close()
	if all, err := bankfile.Unpack(b.Bytes()); err != nil || len(all) != 2 || string(all[1]) != camt053 {
		t.Errorf("%d files are in it (%v)", len(all), err)
	}
	b.Reset()
	z = zip.NewWriter(&b)
	w, _ := z.Create("large.xml")
	_, _ = w.Write(make([]byte, bankfile.Largest+1))
	_ = z.Close()
	if _, err := bankfile.Unpack(b.Bytes()); !bankfile.IsError(err) {
		t.Errorf("a small archive with a large file: %v", err)
	}
	if _, err := bankfile.Unpack([]byte("PK\x03\x04 no")); !bankfile.IsError(err) {
		t.Errorf("a broken archive: %v", err)
	}
}

// FuzzFiles: whatever somebody uploads, nothing breaks.
func FuzzFiles(f *testing.F) {
	f.Add([]byte(camt053))
	f.Add([]byte("Date,Amount,Description\n2027-01-04,5,a\n"))
	f.Add([]byte("\"Datum\";\"Betrag\"\n04.01.27;-1.147,80\n"))
	f.Fuzz(func(_ *testing.T, content []byte) {
		if bankfile.IsXML(content) {
			_, _ = bankfile.XML(content)
			return
		}
		if tab, c, err := bankfile.CSV(content); err == nil {
			_, _ = tab.Entries(c, "EUR")
		}
	})
}
