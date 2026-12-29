// SPDX-License-Identifier: AGPL-3.0-only

// Package post has the rules for mail (ADR-0037) that the control plane and the
// agent share: names of addresses, passwords, and the keys that sign.
package post

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/mailreport"
)

// The kinds of objects in a node's desired state: its mail server, and a domain
// with mail on it.
const (
	ServerKind = "mail_server"
	DomainKind = "mail_domain"
)

// Ports are where others bring mail (25), and where mail programs connect.
var Ports = append([]uint32{25}, SignInPorts...)

// SignInPorts are those at which one can sign in.
var SignInPorts = []uint32{465, 587, 993, 995}

// Where webmail finds the mail server, on the loopback alone (ADR-0039).
const (
	WebmailIMAP  = 143
	WebmailSieve = 4190
	WebmailSMTP  = 10587
)

const (
	// MinSize and MaxSize bound how much mail a mailbox may have, and UsualSize is
	// what it gets if nobody says.
	MinSize   = 10 << 20
	MaxSize   = 1 << 40
	UsualSize = 1 << 30
	// MaxPasswords is how many passwords a mailbox may have.
	MaxPasswords = 10
	// MaxNames is how many mailboxes a domain may have, and how many addresses.
	MaxNames = 1000
	// MaxTargets is to how many addresses one may lead.
	MaxTargets = 50
	// MinPassword is how long a password must be that somebody chose, and
	// maxPassword how long bcrypt reads it.
	MinPassword = 12
	maxPassword = 72
	maxName     = 64
	maxAddress  = 254
)

// JunkFrom is the score of Rspamd's from which on a message goes into a mailbox's
// Junk, by how strict the mailbox is; 0 for never (ADR-0038).
var JunkFrom = map[string]uint32{"off": 0, "careful": 10, "normal": 6, "strict": 4}

const (
	// MaxSenders is how many senders each of a mailbox's lists may have.
	MaxSenders = 200
	// LearnedEnough is from how many messages of spam, and as many good ones, on the
	// filter uses what it learned.
	LearnedEnough = 200
)

// SenderList is a list of addresses that send spam. It answers in the DNS, below Zone,
// and at Link one looks an address up, and has it taken off.
type SenderList struct{ Zone, Name, Link string }

// Spamhaus is the list that most providers ask.
const Spamhaus = "zen.spamhaus.org"

// SenderLists are those that Innkeeper asks about its servers' own addresses.
var SenderLists = []SenderList{
	{Spamhaus, "Spamhaus", "https://check.spamhaus.org/"},
	{"bl.spamcop.net", "SpamCop", "https://www.spamcop.net/bl.shtml"},
	{"psbl.surriel.com", "PSBL", "https://psbl.org/remove"},
}

// LetGoFor is for how long a server is told that somebody ended a stop of its.
const LetGoFor = 7 * 24 * time.Hour

// nameForm is what may be before the @ of an address here. Others elsewhere may
// have more.
var nameForm = regexp.MustCompile(`^[a-z0-9]+(['._-]+[a-z0-9]+)*$`)

// CheckName returns the part before the @ as it is kept.
func CheckName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	switch {
	case name == "":
		return "", errors.New("enter what is before the @")
	case strings.Contains(name, "@"):
		return "", errors.New("enter only what is before the @")
	case strings.Contains(name, "+"):
		return "", errors.New("a + is for the mailbox's owner: what comes after it arrives there, too")
	case len(name) > maxName:
		return "", fmt.Errorf("at most %d characters", maxName)
	case !nameForm.MatchString(name):
		return "", errors.New("use letters from a to z, digits, and . - _ between them")
	case name == mailreport.Name:
		return "", errors.New(name + " is for other providers' reports, which Innkeeper reads: choose another name")
	}
	return name, nil
}

// addressForm is the form of an address elsewhere, before the @.
var addressForm = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+(\\.[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+)*$")

// CheckAddress returns a whole address as it is kept. The part before the @ stays
// as it is, as another server may tell capitals from small letters.
func CheckAddress(address string) (string, error) {
	address = strings.TrimSpace(address)
	i := strings.LastIndexByte(address, '@')
	if i < 0 {
		return "", fmt.Errorf("%q is not an address such as anna@example.com", address)
	}
	domain, err := zone.CheckDomain(address[i+1:])
	if err != nil || !addressForm.MatchString(address[:i]) || i > maxName || len(address) > maxAddress {
		return "", fmt.Errorf("%q is not an address such as anna@example.com", address)
	}
	return address[:i] + "@" + domain, nil
}

// CheckSender returns an entry of a mailbox's lists of senders as it is kept: an
// address, or a domain with all that is below it.
func CheckSender(sender string) (string, error) {
	sender = strings.ToLower(strings.TrimSpace(sender))
	if domain := strings.TrimPrefix(strings.TrimPrefix(sender, "*"), "@"); !strings.Contains(domain, "@") {
		if d, err := zone.CheckDomain(strings.TrimPrefix(domain, ".")); err == nil {
			return d, nil
		}
	} else if a, err := CheckAddress(sender); err == nil {
		return a, nil
	}
	return "", fmt.Errorf("%q is neither an address such as anna@example.com nor a domain such as example.com", sender)
}

// letters of passwords, without those that look alike.
const letters = "abcdefghjkmnpqrstuvwxyz23456789"

// NewPassword makes a password that a phone can be given by hand: four groups of
// five letters and digits, which nobody guesses.
func NewPassword() string {
	var b strings.Builder
	var random [1]byte
	for n := 0; n < 20; {
		_, _ = rand.Read(random[:])
		if int(random[0]) >= 256-256%len(letters) {
			continue // the first ones would come more often
		}
		if n > 0 && n%5 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(letters[int(random[0])%len(letters)])
		n++
	}
	return b.String()
}

// CheckPassword says what is wrong with a password that somebody chose.
func CheckPassword(password, address string) error {
	name, domain, _ := strings.Cut(strings.ToLower(address), "@")
	low := strings.ToLower(password)
	switch {
	case len(password) < MinPassword:
		return fmt.Errorf("a password of one's own has at least %d characters: a few words are easy to remember", MinPassword)
	case len(password) > maxPassword:
		return fmt.Errorf("at most %d characters", maxPassword)
	case strings.ContainsFunc(password, func(r rune) bool { return r < ' ' || r == 0x7f }):
		return errors.New("it has characters that nobody can type")
	case distinct(low) < 6:
		return errors.New("it has the same characters again and again")
	case strings.Contains(low, name) && len(low)-len(name) < 8 || strings.Contains(low, domain) && len(low)-len(domain) < 8:
		return errors.New("it is too close to the address")
	}
	return nil
}

func distinct(s string) int {
	seen := map[rune]bool{}
	for _, r := range s {
		seen[r] = true
	}
	return len(seen)
}

// HashPassword returns a password's hash in the form that Dovecot knows.
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return "{BLF-CRYPT}" + string(b), nil
}

// PasswordKey tells a password from the others of its mailbox, by its hash. The hash
// has a salt, so the key says nothing about the password.
func PasswordKey(hash string) string {
	sum := sha256.Sum256([]byte(hash))
	return hex.EncodeToString(sum[:8])
}

// Key signs what a domain sends (DKIM).
type Key struct {
	// Selector is the key's name in the DNS, before ._domainkey.
	Selector string
	// Record is what the DNS has under it.
	Record string
	// Private is a PEM.
	Private string
}

// keyBits is what the big providers recommend, and all read.
const keyBits = 2048

// NewKey makes a key, whose name says when.
func NewKey(now time.Time) (Key, error) {
	k, err := rsa.GenerateKey(rand.Reader, keyBits)
	if err != nil {
		return Key{}, fmt.Errorf("make a key: %w", err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return Key{}, fmt.Errorf("make a key: %w", err)
	}
	public, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return Key{}, fmt.Errorf("make a key: %w", err)
	}
	return Key{
		Selector: "ik" + now.UTC().Format("200601"),
		Record:   "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(public),
		Private:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})),
	}, nil
}

// mailIDs is where the user IDs begin that projects' mail has: far from those of
// people and of projects, below those of containers.
const mailIDs = 900_000_000

// UserID is the user of a project's mail. It is not the project's own: what its
// programs write to and read is theirs, and mail is not (ADR-0037, decision 12).
func UserID(uid uint32) (uint32, error) {
	if uid < account.MinUID || uid > account.MaxUID {
		return 0, fmt.Errorf("%d is no project's user", uid)
	}
	return mailIDs + uid - account.MinUID, nil
}

// IsMailUser reports whether a user is the one of a project's mail.
func IsMailUser(id uint32) bool { return id >= mailIDs && id <= mailIDs+account.MaxUID-account.MinUID }

// webmailIDs is where the user IDs begin that projects' webmail has: a program that all
// the internet reaches gets nothing that is the mail's (ADR-0039, decision 4).
const webmailIDs = 910_000_000

// WebmailUserID is the user of a project's webmail.
func WebmailUserID(uid uint32) (uint32, error) {
	if uid < account.MinUID || uid > account.MaxUID {
		return 0, fmt.Errorf("%d is no project's user", uid)
	}
	return webmailIDs + uid - account.MinUID, nil
}
