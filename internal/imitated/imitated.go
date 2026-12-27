// SPDX-License-Identifier: AGPL-3.0-only

// Package imitated knows the names of banks and firms that false pages like to use (ADR-0052). A
// customer's domain with such a name, or a page that asks for a password under one, is worth a
// look by the host. It may be all right: nobody is refused because of it.
package imitated

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// Name is a bank or a firm.
type Name struct {
	// Name is as it is written.
	Name string
	// words are what a domain or a page has of it, in small letters without blanks.
	words []string
	// own are its domains.
	own []string
}

// names are those that lists of false pages have most often, in the countries of our hosts. Each
// word is long or odd enough not to be a part of others: "apple" or "chase" would find
// orchards and hunters.
var names = []Name{
	{"PayPal", []string{"paypal"}, []string{"paypal.com", "paypal.me", "paypalobjects.com"}},
	{"Klarna", []string{"klarna"}, []string{"klarna.com"}},
	{"Stripe", []string{"stripe-", "-stripe"}, []string{"stripe.com"}},
	{"Microsoft", []string{"microsoft", "office365", "onedrive", "sharepoint"}, []string{"microsoft.com", "office.com", "live.com", "microsoftonline.com", "sharepoint.com", "outlook.com"}},
	{"Apple", []string{"appleid", "icloud"}, []string{"apple.com", "icloud.com"}},
	{"Google", []string{"google", "gmail"}, []string{"google.com", "gmail.com"}},
	{"Amazon", []string{"amazon"}, []string{"amazon.com", "amazon.de", "amazon.co.uk", "amazon.fr", "amazonaws.com"}},
	{"Netflix", []string{"netflix"}, []string{"netflix.com"}},
	{"Facebook", []string{"facebook"}, []string{"facebook.com"}},
	{"Instagram", []string{"instagram"}, []string{"instagram.com"}},
	{"WhatsApp", []string{"whatsapp"}, []string{"whatsapp.com"}},
	{"Telegram", []string{"telegram"}, []string{"telegram.org"}},
	{"Steam", []string{"steamcommunity", "steampowered"}, []string{"steamcommunity.com", "steampowered.com"}},
	{"Coinbase", []string{"coinbase"}, []string{"coinbase.com"}},
	{"Binance", []string{"binance"}, []string{"binance.com"}},
	{"MetaMask", []string{"metamask"}, []string{"metamask.io"}},
	{"Trezor", []string{"trezor"}, []string{"trezor.io"}},
	{"DHL", []string{"dhl-", "-dhl", "dhlpaket", "dhlexpress"}, []string{"dhl.de", "dhl.com"}},
	{"Deutsche Post", []string{"deutschepost"}, []string{"deutschepost.de"}},
	{"DocuSign", []string{"docusign"}, []string{"docusign.com", "docusign.net"}},
	{"Sparkasse", []string{"sparkasse"}, []string{"sparkasse.de", "sparkasse.at"}},
	{"Volksbank", []string{"volksbank", "raiffeisen"}, []string{"volksbank.de", "vr.de", "raiffeisen.at", "raiffeisen.ch"}},
	{"Deutsche Bank", []string{"deutschebank"}, []string{"deutsche-bank.de", "db.com"}},
	{"Commerzbank", []string{"commerzbank", "comdirect"}, []string{"commerzbank.de", "comdirect.de"}},
	{"Postbank", []string{"postbank"}, []string{"postbank.de"}},
	{"DKB", []string{"dkbbank", "dkb-", "-dkb"}, []string{"dkb.de"}},
	{"ING", []string{"ingdiba", "ing-diba"}, []string{"ing.de", "ing.com"}},
	{"N26", []string{"n26-", "-n26"}, []string{"n26.com"}},
	{"Santander", []string{"santander"}, []string{"santander.de", "santander.com", "santander.co.uk"}},
	{"HypoVereinsbank", []string{"hypovereinsbank", "unicredit"}, []string{"hypovereinsbank.de", "unicredit.it"}},
	{"Bank of America", []string{"bankofamerica"}, []string{"bankofamerica.com"}},
	{"Wells Fargo", []string{"wellsfargo"}, []string{"wellsfargo.com"}},
	{"Chase", []string{"chasebank", "jpmorgan"}, []string{"chase.com", "jpmorgan.com"}},
	{"Capital One", []string{"capitalone"}, []string{"capitalone.com"}},
	{"American Express", []string{"americanexpress"}, []string{"americanexpress.com"}},
	{"HSBC", []string{"hsbc"}, []string{"hsbc.com", "hsbc.co.uk"}},
	{"Barclays", []string{"barclays"}, []string{"barclays.co.uk", "barclays.com"}},
	{"Lloyds", []string{"lloydsbank"}, []string{"lloydsbank.com"}},
	{"NatWest", []string{"natwest"}, []string{"natwest.com"}},
	{"Crédit Agricole", []string{"creditagricole"}, []string{"credit-agricole.fr"}},
	{"BNP Paribas", []string{"bnpparibas"}, []string{"bnpparibas.com", "bnpparibas.net"}},
	{"USPS", []string{"usps"}, []string{"usps.com"}},
	{"HMRC", []string{"hmrc"}, []string{"service.gov.uk"}},
	{"ELSTER", []string{"elster-", "-elster", "elsteronline"}, []string{"elster.de"}},
	{"IRS", []string{"irsgov", "irs-gov"}, []string{"irs.gov"}},
}

// likeLetters are what false names put in the place of a letter.
var likeLetters = strings.NewReplacer(
	"0", "o", "1", "l", "3", "e", "5", "s", "rn", "m", "vv", "w",
	"а", "a", "е", "e", "о", "o", "р", "p", "с", "c", "у", "y", "х", "x", "і", "i", "ѕ", "s", "ԁ", "d", "ɡ", "g", "ӏ", "l", // Cyrillic and others
	"α", "a", "ο", "o", "ρ", "p", "ν", "v", "ι", "i",
	"ä", "a", "á", "a", "à", "a", "â", "a", "ö", "o", "ó", "o", "ô", "o", "ü", "u", "é", "e", "è", "e", "ê", "e", "í", "i", "ì", "i", "ı", "i", "ł", "l", "ñ", "n", "ç", "c",
)

// InDomain returns the name that a domain has in it and that is somebody else's, such as
// "PayPal" for paypa1-login.com. Empty if there is none.
func InDomain(domain string) string {
	domain = strings.ToLower(strings.TrimSuffix(domain, "."))
	if readable, err := idna.ToUnicode(domain); err == nil {
		domain = readable
	}
	// What anybody can have, such as com, says nothing.
	suffix, _ := publicsuffix.PublicSuffix(domain)
	name := strings.TrimSuffix(strings.TrimSuffix(domain, suffix), ".")
	for _, n := range names {
		if n.owns(domain) {
			return ""
		}
	}
	for _, text := range []string{name, likeLetters.Replace(name)} {
		plain := strings.NewReplacer("-", "", ".", "").Replace(text)
		for _, n := range names {
			for _, w := range n.words {
				in := plain
				if strings.Contains(w, "-") {
					// A short one has to stand by itself.
					in = strings.ReplaceAll(text, ".", "-")
				}
				if strings.Contains(in, w) {
					return n.Name
				}
			}
		}
	}
	return ""
}

func (n Name) owns(domain string) bool {
	for _, own := range n.own {
		if domain == own || strings.HasSuffix(domain, "."+own) {
			return true
		}
	}
	return false
}

// inWords are the names that a text can have as a word of its own, although they are too short to
// be looked for in the middle of others.
var inWords = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(dhl|dkb|n26|ing-diba|elster|irs|apple[ -]?id|chase bank|usps|hmrc|hsbc)(?:$|[^\p{L}\p{N}])`)

// InText returns the name that a short text has in it, such as the title of a page. Empty if there
// is none.
func InText(text string) string {
	if m := inWords.FindStringSubmatch(text); m != nil {
		return strings.ToUpper(m[1])
	}
	plain := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
	for _, t := range []string{plain, likeLetters.Replace(plain)} {
		for _, n := range names {
			for _, w := range n.words {
				// Short ones are above.
				if len(w) >= 6 && !strings.Contains(w, "-") && strings.Contains(t, w) {
					return n.Name
				}
			}
		}
	}
	return ""
}
