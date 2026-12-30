// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"cmp"
	"slices"
	"strings"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/pdf"
	"github.com/yacineoualid/innkeeper/internal/qr"
)

// sepa are the countries whose accounts take part in the Single Euro Payments Area.
var sepa = strings.Fields("AD AL AT BE BG CH CY CZ DE DK EE ES FI FR GB GI GR HR HU IE IS IT LI LT LU LV MC MD ME MK MT NL NO PL PT RO RS SE SI SK SM VA")

// payText is what is in the code for a bill: that of the European Payments Council for
// transfers in euros (EPC069-12), which banking apps in Europe read. Empty where there is
// none.
func payText(d *billingv1.InvoiceDetails) string {
	i, seller := d.GetInvoice(), d.GetParties().GetSeller()
	bank := seller.GetBank()
	iban := strings.ReplaceAll(bank.GetNumber(), " ", "")
	owed := i.GetOwed()
	if i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE || i.GetNumber() == "" || i.GetMovingSince() != nil || owed.GetCurrency() != "EUR" || owed.GetUnits() < 1 || owed.GetUnits() > 999_999_999_99 ||
		!isIBAN(iban) || !slices.Contains(sepa, iban[:2]) {
		return ""
	}
	bic := ""
	if isBIC(bank.GetBankCode()) {
		bic = bank.GetBankCode()
	}
	name := []rune(cmp.Or(bank.GetHolder(), seller.GetName()))
	return strings.Join([]string{"BCD", "002", "1", "SCT", bic, string(name[:min(len(name), 70)]), iban, "EUR" + plain(owed), "", i.GetReference()}, "\n")
}

// PayCode is the code with which a customer's banking app fills in the transfer, or nil.
func PayCode(d *billingv1.InvoiceDetails) *qr.Code {
	text := payText(d)
	if text == "" {
		return nil
	}
	c, err := qr.Encode([]byte(text))
	if err != nil {
		return nil // a name of 70 letters fits, whatever they are
	}
	return c
}

// PayCodeMessage is PayCode as the contract has it.
func PayCodeMessage(d *billingv1.InvoiceDetails) *billingv1.PayCode {
	c := PayCode(d)
	if c == nil {
		return nil
	}
	out := &billingv1.PayCode{Size: uint32(c.Size), Dark: make([]byte, (c.Size*c.Size+7)/8)} //nolint:gosec // up to 69
	for i := range c.Size * c.Size {
		if c.Dark(i%c.Size, i/c.Size) {
			out.Dark[i/8] |= 1 << (7 - i%8)
		}
	}
	return out
}

// drawCode draws a code with its top left corner at x and y.
func drawCode(p *pdf.Page, c *qr.Code, x, y, width float64) {
	one := width / float64(c.Size)
	var boxes []pdf.Rect
	for row := range c.Size {
		for from := 0; from < c.Size; from++ {
			to := from
			for to < c.Size && c.Dark(to, row) {
				to++
			}
			if to > from {
				boxes = append(boxes, pdf.Rect{X: x + float64(from)*one, Y: y + float64(row)*one, Width: float64(to-from) * one, Height: one})
				from = to
			}
		}
	}
	p.Boxes(pdf.Gray(0), boxes)
}
