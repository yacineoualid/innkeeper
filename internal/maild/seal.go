// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"strconv"
	"strings"
	"time"
)

// What is forwarded goes out with a sender of this server, as the next one asks
// whether the first sender's domain sends from here (SPF). The first sender is
// in it, so that a report of failure finds the way back, and a seal, so that
// nobody else can have this server send reports to whom they like. This is the
// Sender Rewriting Scheme (SRS), as other servers have it, too.
const (
	sealMark = "srs0="
	// sealDays is for how long a report of failure finds the way back.
	sealDays = 21
	// maxLocal is how long the name of an address may be (RFC 5321).
	maxLocal = 64
	day      = 24 * time.Hour
)

var sealText = base32.HexEncoding.WithPadding(base32.NoPadding)

// now is the clock, for tests.
var now = time.Now

func (v *view) mac(stamp, domain, local string) string {
	m := hmac.New(sha256.New, v.Seal)
	// Postfix asks for addresses in lower case.
	m.Write([]byte(stamp + "\x00" + strings.ToLower(domain) + "\x00" + strings.ToLower(local)))
	return strings.ToLower(sealText.EncodeToString(m.Sum(nil))[:10])
}

// today is the day, in two letters that come again after 1024 days.
func today() int64 { return now().Unix() / int64(day/time.Second) % 1024 }

// resend returns the sender with which mail from elsewhere goes on. Mail from here
// keeps its own, and so does a report of failure, which has none.
func (v *view) resend(sender string) string {
	i := strings.LastIndexByte(sender, '@')
	if i <= 0 || i == len(sender)-1 {
		return ""
	}
	local, domain := sender[:i], sender[i+1:]
	if v.ours(domain) {
		return ""
	}
	stamp := strconv.FormatInt(today(), 32)
	out := "SRS0=" + v.mac(stamp, domain, local) + "=" + stamp + "=" + domain + "=" + local
	if len(out) > maxLocal {
		// The next server may refuse a name that is too long. Then a report of
		// failure does not find the way back, and the mail arrives.
		return "forwarded@" + v.Host
	}
	return out + "@" + v.Host
}

// ours reports whether a domain is one of this server's, also if it leads
// elsewhere yet: its mail is not somebody else's that is forwarded.
func (v *view) ours(domain string) bool {
	return v.domains[strings.ToLower(domain)] != nil || strings.EqualFold(domain, v.Host)
}

// unseal returns the first sender from an address that resend made.
func (v *view) unseal(address string) (string, bool) {
	local, _, ok := strings.Cut(address, "@")
	if !ok || len(local) < len(sealMark) || !strings.EqualFold(local[:len(sealMark)], sealMark) {
		return "", false
	}
	f := strings.SplitN(local[len(sealMark):], "=", 4)
	if len(f) != 4 || f[2] == "" || f[3] == "" {
		return "", false
	}
	stamp := strings.ToLower(f[1])
	made, err := strconv.ParseInt(stamp, 32, 64)
	if err != nil || made < 0 || made >= 1024 || (today()-made+1024)%1024 > sealDays {
		return "", false
	}
	if !hmac.Equal([]byte(strings.ToLower(f[0])), []byte(v.mac(stamp, f[2], f[3]))) {
		return "", false
	}
	return f[3] + "@" + f[2], true
}
