// SPDX-License-Identifier: AGPL-3.0-only

// Package bankfile reads what came in on a bank account from the files that banks give: XML
// in the formats CAMT.052, 053 and 054 (ISO 20022), and tables (CSV), which each bank writes
// in its own way (ADR-0047, decision 13). What went out is counted, and nothing more.
package bankfile

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
)

const (
	// Largest is how large a file can be, also once it is unpacked.
	Largest = 16 << 20
	// most is how many entries a file can have.
	most = 50_000
)

// Error is what is wrong with a file, for people.
type Error struct{ Text string }

func (e *Error) Error() string { return e.Text }

func wrong(format string, args ...any) error { return &Error{fmt.Sprintf(format, args...)} }

// Entry is money that came.
type Entry struct {
	On     time.Time
	Amount money.Amount
	// Payer is who sent it, and PayerAccount their account, where the bank says so.
	Payer, PayerAccount string
	// Reference is one of the kind that has a place of its own (ISO 11649), and Text what the
	// payer wrote.
	Reference, Text string
	// Key is the same whenever the same entry comes, also in another file.
	Key string
}

// File is what is in a file.
type File struct {
	// Accounts are those that the file is about, where it says so.
	Accounts []string
	Entries  []Entry
	// Out is how many entries were not money that came, or are not booked yet.
	Out int
}

// add puts an entry in. Two that are the same in all are told apart by their number, as
// somebody may pay the same twice on a day.
func (f *File) add(account string, seen map[string]int, e Entry, id string) {
	parts := []string{account, e.On.Format(time.DateOnly), e.Amount.String(), id, e.Payer, e.PayerAccount, e.Reference, e.Text}
	hash := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	base := hex.EncodeToString(hash[:16])
	seen[base]++
	e.Key = base + "-" + strconv.Itoa(seen[base])
	f.Entries = append(f.Entries, e)
}

// Unpack returns the files in an archive, which some banks give, or the file itself.
func Unpack(content []byte) ([][]byte, error) {
	if !bytes.HasPrefix(content, []byte("PK\x03\x04")) {
		return [][]byte{content}, nil
	}
	z, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return nil, wrong("the archive cannot be opened: %v", err)
	}
	var out [][]byte
	left := int64(Largest)
	for _, f := range z.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, wrong("a file in the archive cannot be opened: %v", err)
		}
		data, err := io.ReadAll(io.LimitReader(r, left+1))
		_ = r.Close()
		if err != nil {
			return nil, wrong("a file in the archive cannot be read: %v", err)
		}
		if left -= int64(len(data)); left < 0 {
			return nil, wrong("the archive has more than %d MB in it", Largest>>20)
		}
		out = append(out, data)
	}
	if len(out) == 0 {
		return nil, wrong("the archive has no files in it")
	}
	return out, nil
}

// IsXML tells XML from a table.
func IsXML(content []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(bytes.TrimPrefix(content, []byte("\xEF\xBB\xBF")), " \t\r\n"), []byte("<"))
}

// decimals reads a number such as "1234.5" as units of a currency.
func decimals(text, currency string) (money.Amount, error) {
	c, ok := money.CurrencyOf(currency)
	if !ok {
		return money.Amount{}, wrong("%.10q is no currency", currency)
	}
	whole, rest, _ := strings.Cut(text, ".")
	for len(rest) > c.Decimals && strings.HasSuffix(rest, "0") {
		rest = rest[:len(rest)-1]
	}
	if len(rest) > c.Decimals || len(whole)+len(rest) == 0 {
		return money.Amount{}, wrong("%.40q is no amount in %s", text, currency)
	}
	digits := whole + rest + strings.Repeat("0", c.Decimals-len(rest))
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || strings.HasPrefix(digits, "+") {
		return money.Amount{}, wrong("%.40q is no amount", text)
	}
	return money.New(n, currency)
}

// line makes one line of text of what banks break into many.
func line(parts ...string) string {
	return strings.Join(strings.Fields(strings.ToValidUTF8(strings.Join(parts, " "), "?")), " ")
}

// IsError reports whether an error is about the file, for people.
func IsError(err error) bool {
	var e *Error
	return errors.As(err, &e)
}
