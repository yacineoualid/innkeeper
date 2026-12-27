// SPDX-License-Identifier: AGPL-3.0-only

package imitated

import "testing"

func TestInDomain(t *testing.T) {
	for domain, want := range map[string]string{
		"paypal-login.com": "PayPal", "secure.paypal.com.evil.example": "PayPal", "paypa1.net": "PayPal", "pay-pal.org": "PayPal", "PAYPAL-Hilfe.de.": "PayPal",
		"xn--pypal-4ve.com":      "PayPal", // with a Cyrillic а
		"rnicrosoft-support.com": "Microsoft", "meine-sparkasse-online.de": "Sparkasse", "deutsche-bank-kunden.de": "Deutsche Bank", "dhl-paket.info": "DHL", "paket.dhl-zoll.com": "DHL",
		"n26-bank.net": "N26", "konto-n26.net": "N26", "amaz0n-gewinn.com": "Amazon", "irs-gov.net": "IRS",
		// They themselves, and those who only have some letters of theirs.
		"paypal.com": "", "www.paypal.com": "", "login.microsoftonline.com": "", "sparkasse.de": "",
		"tulips.example": "", "anna-baeckerei.de": "", "appletree-garden.co.uk": "", "chase-hunting.com": "", "goldhlava.cz": "", "stripes-and-dots.com": "", "barn26.de": "",
		"elsterwerda.de": "", "post-bankett.de": "Postbank", "modern-art.com": "", "corner-shop.co.uk": "", "": "",
	} {
		if got := InDomain(domain); got != want {
			t.Errorf("InDomain(%q) = %q, want %q", domain, got, want)
		}
	}
}
