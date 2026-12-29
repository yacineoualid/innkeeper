// SPDX-License-Identifier: AGPL-3.0-only

// Package oldserver reaches a running server with accounts that come here
// (ADR-0063): over SSH, as root, with a key that was made for this one server.
//
// What runs there is a short list, and all of it is in the file of the panel
// (cpanel.go is the only one for now). Nothing of what comes back is trusted:
// whoever has a site over there may have taken the server over.
package oldserver

import "context"

// List is what an old server has.
type List struct {
	// Panel is the panel's name for people, Version its version, and System that
	// of the operating system.
	Panel, Version, System string
	Accounts               []Account
	Packages               []Package `json:",omitempty"`
	// Homes are the file systems with the accounts' homes.
	Homes []Space `json:",omitempty"`
	// Notes are what could not be read.
	Notes []string `json:",omitempty"`
}

// Account is an account on an old server.
type Account struct {
	User string
	// Domain is the main one, and Domains are all others, with subdomains.
	Domain  string
	Domains []string `json:",omitempty"`
	// Package is empty if it has none. Owner is root, or a reseller's account.
	Package, Owner, Contact string
	// Bytes and Files are what it takes on the disk, with its mail and databases.
	Bytes, Files int64
	// Limit is how much it may take, in bytes; 0 for no limit.
	Limit int64
	// Partition is the folder with its home, such as /home2.
	Partition string
	Suspended bool   `json:",omitempty"`
	Reason    string `json:",omitempty"`
	Since     int64  // Unix seconds, or 0
	// PHP are the versions of its sites, such as 8.2.
	PHP []string `json:",omitempty"`
	// Mail is the form of its mailboxes: maildir or mdbox.
	Mail string
	// Elsewhere are other servers of the panel's that have a part of it, such as its
	// mail.
	Elsewhere []string `json:",omitempty"`
}

// Package is what a host sells there: the limits of its accounts.
type Package struct {
	Name string
	// Unlimited is -1, for each of them.
	DiskMB, TrafficMB                              int64
	Addons, Aliases, Subdomains                    int64
	Mailboxes, MailboxMB, Databases, FTP, MailHour int64
	Shell                                          bool
}

// Unlimited is what a limit is without one.
const Unlimited = -1

// Space is a file system.
type Space struct {
	Folder      string
	Bytes, Free int64
}

// Panel is a program for hosts that old servers have. Innkeeper knows how to ask
// cPanel. Others may come.
type Panel interface {
	// List asks what there is.
	List(ctx context.Context, c Runner) (*List, error)
	// Pack brings an account's archive here, without its home. Open reads what it leaves.
	Pack(ctx context.Context, c Runner, k Packing) error
	// CountMail says how many messages an account's mailboxes have, by their folders below
	// its mail, such as example.com/info.
	CountMail(ctx context.Context, c Runner, name string) (map[string]int64, error)
}
