// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"archive/tar"
	"io"
	"maps"
	"slices"
	"strings"
)

// Contents is what an import needs of an archive besides its files and
// databases, and what a Manifest only counts: much of it is secret. It is kept
// no longer than the import takes.
type Contents struct {
	// Cron is the account's crontab. Its lines can hold passwords.
	Cron string `json:"cron,omitempty"`
	// SSHKeys is its authorized_keys file.
	SSHKeys string `json:"ssh_keys,omitempty"`
	// Zones are the zone files, by domain.
	Zones map[string]string `json:"zones,omitempty"`
	// Logins are the database users with what mysql.sql has of their passwords.
	Logins []Login `json:"logins,omitempty"`
	// Mailboxes are the hashes of mailboxes' passwords, by address.
	Mailboxes map[string]string `json:"mailboxes,omitempty"`
	// FTP are the hashes of FTP logins' passwords.
	FTP map[string]string `json:"ftp,omitempty"`
	// DKIM are the private keys that sign mail, as PEM, by domain.
	DKIM map[string]string `json:"dkim,omitempty"`
	// Answers are what addresses send while their owners are away.
	Answers []Answer `json:"answers,omitempty"`
}

// Answer is an autoresponder, as its files are. Both have what people wrote.
type Answer struct {
	Address string `json:"address"`
	// Text is the message, with some header fields before it.
	Text string `json:"text"`
	// Settings are its first and last time, and how often it answers.
	Settings string `json:"settings,omitempty"`
}

// Login is a database user of the Manifest, with its secret.
type Login struct {
	Name string `json:"name"`
	Host string `json:"host"`
	// Scheme says what Secret is, as the user's PasswordScheme.
	Scheme string `json:"scheme"`
	Secret []byte `json:"secret"`
}

// ReadAll is Read, and returns what an import needs besides.
func (a *Archive) ReadAll(lim Limits) (*Manifest, *Contents, error) {
	s, err := a.scan(lim, nil)
	if err != nil {
		return nil, nil, err
	}
	out := &Contents{Cron: string(s.crontab), SSHKeys: string(s.sshKeys)}
	for _, z := range s.m.Zones {
		if out.Zones == nil {
			out.Zones = map[string]string{}
		}
		for name, b := range s.zones {
			if strings.EqualFold(name, z.Domain) {
				out.Zones[z.Domain] = string(b)
			}
		}
	}
	for _, u := range s.m.Databases.Users {
		if secret, ok := s.secrets[u.Name+"\x00"+u.Host]; ok {
			out.Logins = append(out.Logins, Login{Name: u.Name, Host: u.Host, Scheme: u.PasswordScheme, Secret: secret})
		}
	}
	out.Mailboxes, out.DKIM = map[string]string{}, map[string]string{}
	for _, a := range s.m.Mail.Accounts {
		if h, ok := s.secrets[a.Address]; ok {
			out.Mailboxes[a.Address] = string(h)
		}
	}
	out.FTP = map[string]string{}
	for _, a := range s.m.FTP {
		if h, ok := s.secrets[ftpSecret+a.Login]; ok {
			out.FTP[a.Login] = string(h)
		}
	}
	for d, key := range s.dkim {
		out.DKIM[d] = string(key)
	}
	for _, a := range slices.Sorted(maps.Keys(s.answers)) {
		out.Answers = append(out.Answers, *s.answers[a])
	}
	return s.m, out, nil
}

// WalkFunc is told of an entry of an archive: its path below the archive's top,
// such as homedir/public_html/index.php, and for a file, its content. Whatever
// it leaves unread is skipped. The name of a hard link's target is below the top,
// too. The header's other names are as they were.
type WalkFunc func(rel string, h *tar.Header, r io.Reader) error

// Walk reads the archive to the end and tells fn of every entry, in the order of
// the archive. It refuses the same archives as Read. An error of fn ends it, and
// is returned as it is.
func (a *Archive) Walk(lim Limits, fn WalkFunc) error {
	s := newScanner(&Manifest{}, lim.withDefaults())
	s.walk = fn
	return s.all(a.Source, "")
}
