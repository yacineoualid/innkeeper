// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
)

// paid is a payment on a statement.
type paid struct{ day, amount, payer, account, reference, text string }

func statement(iban string, all ...paid) []byte {
	var b strings.Builder
	b.WriteString(`<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.02"><BkToCstmrStmt><Stmt><Acct><Id><IBAN>` + iban + `</IBAN></Id></Acct>`)
	for _, p := range all {
		fmt.Fprintf(&b, `<Ntry><Amt Ccy="EUR">%s</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts>BOOK</Sts><BookgDt><Dt>%s</Dt></BookgDt><NtryDtls><TxDtls><RltdPties><Dbtr><Nm>%s</Nm></Dbtr><DbtrAcct><Id><IBAN>%s</IBAN></Id></DbtrAcct></RltdPties><RmtInf><Ustrd>%s</Ustrd><Strd><CdtrRefInf><Ref>%s</Ref></CdtrRefInf></Strd></RmtInf></TxDtls></NtryDtls></Ntry>`,
			p.amount, p.day, p.payer, p.account, p.text, p.reference)
	}
	return []byte(b.String() + `</Stmt></BkToCstmrStmt></Document>`)
}

const ownAccount = "DE89370400440532013000"

func (h *harness) load(content []byte, columns *billingv1.BankColumns) *billingv1.LoadBankFileResponse {
	h.t.Helper()
	res, err := h.s.LoadBankFile(h.ctx, &billingv1.LoadBankFileRequest{Content: content, Columns: columns})
	h.ok("load a file", err)
	return res
}

func (h *harness) entries() map[string]*billingv1.BankEntry {
	h.t.Helper()
	res, err := h.s.ListBankEntries(h.ctx, &billingv1.ListBankEntriesRequest{})
	h.ok("list what came in", err)
	out := map[string]*billingv1.BankEntry{}
	for _, e := range res.GetEntries() {
		out[e.GetPayer()] = e
	}
	return out
}

func (h *harness) book(e *billingv1.BankEntry, customer, invoice string) *billingv1.BookBankEntriesResponse {
	h.t.Helper()
	res, err := h.s.BookBankEntries(h.ctx, &billingv1.BookBankEntriesRequest{Bookings: []*billingv1.BankBooking{{EntryId: e.GetId(), CustomerId: customer, InvoiceId: invoice}}})
	h.ok("book a payment", err)
	return res
}

func TestFindsBills(t *testing.T) {
	h := newHarness(t)
	bert, cleo := h.customer("Berts Bikes GmbH"), h.customer("Cléo Müller")
	a := h.bill(h.anna, line("Hosting", 500)).GetInvoice()  // INV-2027-0001
	b := h.bill(bert, line("Hosting", 1000)).GetInvoice()   // INV-2027-0002
	c := h.bill(cleo, line("Hosting", 1500)).GetInvoice()   // INV-2027-0003
	c2 := h.bill(cleo, line("Hosting", 1000)).GetInvoice()  // INV-2027-0004
	h.bill(h.anna, line("Two of the same", 2000))           // INV-2027-0005
	h.bill(bert, line("Two of the same", 2000))             // INV-2027-0006
	settled := h.bill(bert, line("Paid", 700)).GetInvoice() // INV-2027-0007
	h.pay(bert, 700, settled.GetId())

	got := h.load(statement(ownAccount,
		paid{"2027-01-05", "5.00", "reference", "", a.GetReference(), ""},
		paid{"2027-01-05", "5.00", "typed by hand", "", "", "rf64 inv2 0270 001 hosting"},
		paid{"2027-01-05", "3.00", "number, too little", "", "", "Rechnung INV-2027-0001 Danke"},
		paid{"2027-01-05", "10.00", "number, broken by the bank", "", "", "INV-20 27-0002"},
		paid{"2027-01-05", "7.00", "paid already", "", "", "INV-2027-0007"},
		paid{"2027-01-05", "10.00", "Muller, Cleo", "", "", "hosting"},
		paid{"2027-01-05", "15.00", "Somebody", "", "", "for my wife"},
		paid{"2027-01-05", "20.00", "one of two", "", "", ""},
		paid{"2027-01-05", "99.00", "nobody", "", "", "2027"},
		paid{"2027-01-05", "15.00", "two customers", "", "", "INV-2027-0001 INV-2027-0002"},
		paid{"2027-01-05", "15.00", "a longer number", "", "", "INV-2027-00011"},
	), nil)
	if got.GetAdded() != 11 || got.GetKnown() != 0 || got.GetOtherAccount() != "" {
		t.Errorf("loaded are %v", got)
	}
	all := h.entries()
	for payer, want := range map[string]struct {
		number  string
		why     billingv1.BankMatch
		certain bool
	}{
		"reference":                  {a.GetNumber(), billingv1.BankMatch_BANK_MATCH_REFERENCE, true},
		"typed by hand":              {a.GetNumber(), billingv1.BankMatch_BANK_MATCH_REFERENCE, true},
		"number, too little":         {a.GetNumber(), billingv1.BankMatch_BANK_MATCH_NUMBER, true},
		"number, broken by the bank": {b.GetNumber(), billingv1.BankMatch_BANK_MATCH_NUMBER, true},
		"paid already":               {settled.GetNumber(), billingv1.BankMatch_BANK_MATCH_NUMBER, true},
		"Muller, Cleo":               {c2.GetNumber(), billingv1.BankMatch_BANK_MATCH_NAME, true},
		"Somebody":                   {c.GetNumber(), billingv1.BankMatch_BANK_MATCH_AMOUNT, false},
		"one of two":                 {"", 0, false},
		"nobody":                     {"", 0, false},
		"two customers":              {c.GetNumber(), billingv1.BankMatch_BANK_MATCH_AMOUNT, false},
		"a longer number":            {c.GetNumber(), billingv1.BankMatch_BANK_MATCH_AMOUNT, false},
	} {
		if e := all[payer]; e.GetInvoiceNumber() != want.number || e.GetMatch() != want.why || e.GetCertain() != want.certain {
			t.Errorf("%s: %s, %v, %v; want %+v", payer, e.GetInvoiceNumber(), e.GetMatch(), e.GetCertain(), want)
		}
	}
	if owed := all["paid already"].GetOwed(); owed.GetUnits() != 0 || owed.GetCurrency() != "EUR" {
		t.Errorf("for the one that is paid, %v is owed", owed)
	}
}

func TestBooksEntries(t *testing.T) {
	h := newHarness(t)
	bert := h.customer("Berts Bikes")
	bill := h.bill(h.anna, line("Hosting", 500)).GetInvoice()
	first := paid{"2027-01-05", "5.00", "Anna", "DE02120300000000202051", bill.GetReference(), ""}
	file := statement(ownAccount, first, paid{"2027-01-05", "8.00", "The tax office", "DE1", "", "back"})
	h.load(file, nil)
	if again := h.load(file, nil); again.GetAdded() != 0 || again.GetKnown() != 2 {
		t.Errorf("the same file again gives %v", again)
	}
	if other := h.load(statement("NL91ABNA0417164300", paid{"2027-01-06", "1.00", "x", "", "", ""}), nil); other.GetOtherAccount() != "NL91ABNA0417164300" {
		t.Errorf("a file of another account gives %v", other)
	}
	all := h.entries()
	anna := all["Anna"]

	// Two who press the button at once book it once.
	var wg sync.WaitGroup
	booked := make([]uint32, 4)
	for i := range booked {
		wg.Go(func() {
			res, err := h.s.BookBankEntries(h.ctx, &billingv1.BookBankEntriesRequest{Bookings: []*billingv1.BankBooking{{EntryId: anna.GetId(), CustomerId: h.anna.String(), InvoiceId: bill.GetId()}}})
			if err != nil {
				t.Error(err)
			}
			booked[i] = res.GetBooked()
		})
	}
	wg.Wait()
	if booked[0]+booked[1]+booked[2]+booked[3] != 1 {
		t.Errorf("it was booked %v times", booked)
	}
	if d := h.read(h.anna, bill.GetId()); d.GetInvoice().GetState() != billingv1.InvoiceState_INVOICE_STATE_SETTLED {
		t.Errorf("the bill is %v", d.GetInvoice())
	}
	if again := h.load(file, nil); again.GetAdded() != 0 || len(h.entries()) != 2 {
		t.Errorf("once it is booked, the file gives %v", again)
	}

	// What is wrong with one is said, and the others are booked.
	tax := all["The tax office"]
	res, err := h.s.BookBankEntries(h.ctx, &billingv1.BookBankEntriesRequest{Bookings: []*billingv1.BankBooking{
		{EntryId: tax.GetId(), CustomerId: uuid.NewString()}, {EntryId: anna.GetId(), CustomerId: h.anna.String()}, {EntryId: all["x"].GetId(), CustomerId: bert.String(), InvoiceId: bill.GetId()}, {EntryId: all["x"].GetId(), CustomerId: bert.String()},
	}})
	h.ok("book some", err)
	if res.GetBooked() != 1 || len(res.GetProblems()) != 3 || !strings.Contains(res.GetProblems()[1].GetProblem(), "somebody booked it") || !strings.Contains(res.GetProblems()[2].GetProblem(), "no such bill") {
		t.Errorf("it is %v", res)
	}

	// Of what is no customer's, nothing is kept but that it was there.
	set, err := h.s.SetAsideBankEntries(h.ctx, &billingv1.SetAsideBankEntriesRequest{EntryIds: []string{tax.GetId(), anna.GetId()}})
	h.ok("set one aside", err)
	if set.GetSetAside() != 1 || h.number(`SELECT count(*) FROM bank_entries WHERE payer LIKE '%tax%'`) != 0 || len(h.entries()) != 0 {
		t.Errorf("set aside are %v", set)
	}
	if again := h.load(file, nil); again.GetAdded() != 0 {
		t.Errorf("then the file gives %v", again)
	}

	// The account is known now.
	h.bill(h.anna, line("Hosting", 900))
	h.load(statement(ownAccount, paid{"2027-02-05", "9.00", "A. E.", first.account, "", "hosting"}, paid{"2027-02-06", "4.00", "A. E. again", first.account, "", "tip"}), nil)
	if e := h.entries()["A. E."]; e.GetMatch() != billingv1.BankMatch_BANK_MATCH_ACCOUNT || !e.GetCertain() || e.GetCustomerId() != h.anna.String() {
		t.Errorf("from an account that paid before: %v", e)
	}
	if e := h.entries()["A. E. again"]; e.GetCustomerId() != h.anna.String() || e.GetCertain() || e.GetInvoiceId() != "" {
		t.Errorf("an amount that fits nothing: %v", e)
	}
}

// TestWrongCustomer: a payment that was somebody else's goes back on the list.
func TestWrongCustomer(t *testing.T) {
	h := newHarness(t)
	bert := h.customer("Berts Bikes")
	h.load(statement(ownAccount, paid{"2027-01-05", "5.00", "Bert", "DE1", "", ""}), nil)
	e := h.entries()["Bert"]
	h.book(e, h.anna.String(), "")
	account := func(c uuid.UUID) *billingv1.ReadAccountResponse {
		res, err := h.s.ReadAccount(h.ctx, &billingv1.ReadAccountRequest{CustomerId: c.String()})
		h.ok("read an account", err)
		return res
	}
	m := account(h.anna).GetMovements()[0]
	if !m.GetFromBank() || m.GetNote() != "Bert" {
		t.Errorf("the movement is %v", m)
	}
	take := &billingv1.TakeBackPaymentRequest{CustomerId: h.anna.String(), MovementId: m.GetId(), Why: "It was Bert's", PutBack: true}
	_, err := h.s.TakeBackPayment(h.ctx, take)
	h.ok("take it back", err)
	if back := h.entries()["Bert"]; back.GetId() != e.GetId() {
		t.Fatalf("on the list is %v", back)
	}
	for _, c := range []uuid.UUID{h.anna, bert} { // also to the same one again
		if res := h.book(e, c.String(), ""); res.GetBooked() != 1 {
			t.Fatalf("it is %v", res)
		}
		if got := account(c).GetBalances()[0].GetCredit().GetUnits(); got != 500 {
			t.Errorf("the credit is %d", got)
		}
		if c == h.anna {
			take.MovementId = account(h.anna).GetMovements()[0].GetId()
			_, err := h.s.TakeBackPayment(h.ctx, take)
			h.ok("take it back once more", err)
		}
	}
	h.pay(bert, 100, "")
	for _, m := range account(bert).GetMovements() {
		if !m.GetFromBank() {
			_, err := h.s.TakeBackPayment(h.ctx, &billingv1.TakeBackPaymentRequest{CustomerId: bert.String(), MovementId: m.GetId(), Why: "x", PutBack: true})
			h.code("put one back that came from no file", err, connect.CodeFailedPrecondition, "no bank's file")
			if again := account(bert); again.GetBalances()[0].GetCredit().GetUnits() != 600 {
				t.Errorf("and yet the credit is %v", again.GetBalances())
			}
		}
	}
}

func TestLoadsTables(t *testing.T) {
	h := newHarness(t)
	table := []byte("Wann;Wieviel;Wer\n04.01.2027;5,00;Anna\n05.01.2027;-5,00;Strom\n")
	res := h.load(table, nil)
	if got := res.GetTable(); len(got.GetHeader()) != 3 || len(got.GetRows()) != 2 || got.GetColumns().GetDate() != 0 || len(h.entries()) != 0 {
		t.Errorf("it looks like %v", got)
	}
	_, err := h.s.LoadBankFile(h.ctx, &billingv1.LoadBankFileRequest{Content: table, Columns: &billingv1.BankColumns{Date: 1, Amount: 3}})
	h.code("with a wrong column", err, connect.CodeInvalidArgument, "row 1")
	if got := h.load(table, &billingv1.BankColumns{Date: 1, Amount: 2, Payer: 3}); got.GetAdded() != 1 || got.GetOut() != 1 {
		t.Errorf("loaded are %v", got)
	}
	if e := h.entries()["Anna"]; e.GetAmount().GetUnits() != 500 || e.GetAmount().GetCurrency() != "EUR" {
		t.Errorf("on the list is %v", e)
	}
	// The next time, it is known.
	if got := h.load(table, nil).GetTable().GetColumns(); got.GetPayer() != 3 || got.GetAmount() != 2 {
		t.Errorf("the next time, the columns are %v", got)
	}
	for name, content := range map[string][]byte{"nothing": {}, "a picture": []byte("\x89PNG\x00"), "another XML": []byte("<a/>"), "a broken archive": []byte("PK\x03\x04")} {
		_, err := h.s.LoadBankFile(h.ctx, &billingv1.LoadBankFileRequest{Content: content})
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSameName(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"EXAMPLE, ANNA", "Anna Example", true},
		{"Jörg Müller", "JOERG MUELLER", true},
		{"Jörg Müller", "Jorg Muller", true},
		{"Cléo Dupont", "cleo dupont", true},
		{"Berts Bikes GmbH", "Berts Bikes", true},
		{"Bäckerei Anna Example GmbH & Co. KG", "Anna Example", true},
		{"Anna Example", "Anna Other", false},
		{"GmbH", "Berts Bikes GmbH", false},
		{"", "", false},
		{"Li", "Li Wei", false},
		{"Bert", "Berta", false},
	} {
		if got := sameName(tc.a, tc.b); got != tc.want {
			t.Errorf("%q and %q: %v", tc.a, tc.b, got)
		}
	}
}
