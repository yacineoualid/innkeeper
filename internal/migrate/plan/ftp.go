// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
)

// FTPLogin is an FTP account to make (ADR-0062).
type FTPLogin struct {
	Login string
	// Folder is the one that it sees, in the home; empty for all of it.
	Folder string
	// Hash is its password's; empty if that cannot be taken over.
	Hash string
}

// ftp takes over the FTP accounts, with the account's own.
func (p *maker) ftp() {
	domains := map[string]bool{}
	for _, s := range p.Sites {
		for _, d := range s.Domains {
			domains[d] = true
		}
	}
	for _, d := range p.Mail {
		domains[d.Name] = true
	}
	taken := map[string]bool{}
	for _, a := range p.m.FTP {
		folder, err := ftp.CheckFolder(a.Home)
		if err != nil {
			p.line(FTP, Stays, a.Login, "Its folder cannot be used here: %v.", err)
			continue
		}
		word, why := Comes, "It has its password."
		name, domain, _ := strings.Cut(a.Login, "@")
		login := name + "@" + strings.ToLower(domain)
		switch {
		case a.Main:
			login = p.Project
		case !domains[strings.ToLower(domain)]:
			login = ftp.Login(name, p.Project)
		}
		if ftp.CheckLogin(login) != nil {
			p.line(FTP, Stays, a.Login, "Nobody can have such a login here: add one in the panel.")
			continue
		}
		if taken[strings.ToLower(login)] {
			p.line(FTP, Stays, a.Login, "It would be %s here, and another one is that already: add one in the panel.", login)
			continue
		}
		if len(p.FTP) == ftp.MaxAccounts {
			p.line(FTP, Stays, a.Login, "A project has at most %d FTP accounts.", ftp.MaxAccounts)
			continue
		}
		taken[strings.ToLower(login)] = true
		hash := p.c.FTP[a.Login]
		if !ftp.TakesHash(hash) {
			hash, word, why = "", Changes, "Its password cannot be taken over: make a new one."
			if a.PasswordScheme == "locked" {
				why = "Nobody could sign in with it there: make a password if somebody is to."
			}
		}
		if !strings.EqualFold(login, a.Login) {
			word, why = Changes, "It is "+login+" here. "+why
		}
		p.FTP = append(p.FTP, FTPLogin{Login: login, Folder: folder, Hash: hash})
		p.line(FTP, word, a.Login, "%s", why)
	}
	if len(p.FTP) > 0 && !p.f.FTPOn {
		why := "FTP is off on this server, so nobody can sign in with FTP programs until you turn it on, on the server's page."
		if p.f.Customer {
			why = "Your host does not offer FTP, so nobody can sign in with FTP programs. Use the files in the panel, or SFTP with a key."
		}
		p.line(FTP, Changes, counted(len(p.FTP), "FTP account", "FTP accounts"), "%s", why)
	}
}
