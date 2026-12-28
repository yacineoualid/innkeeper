// SPDX-License-Identifier: AGPL-3.0-only

// Package cpmove reads cPanel account archives without extracting them and
// describes what they hold: the inventory from which an import is planned
// (ADR-0018).
//
// The archives are those that cPanel's pkgacct and backup tools write, such
// as cpmove-USER.tar.gz, backup-DATE_USER.tar.gz and USER.tar, with or
// without gzip. They are untrusted input. Read refuses an archive with an
// entry that could land outside its place, skips entries that Innkeeper
// never imports, reads metadata files only up to a limit, and keeps no
// secret: password hashes, keys and cron lines are described, not kept.
//
// cPanel documents which items an archive holds but not most of their
// formats, and says that they can change. Read parses the items it knows,
// lists the others, and turns a broken item into a warning instead of
// refusing the archive. Only the account file is required.
package cpmove

import "time"

// Manifest describes an archive. It holds no secret, so it is safe to
// print or store.
type Manifest struct {
	// TopDir is the archive's top-level directory, such as cpmove-jdoe, or
	// "" when the items are at the top of the archive.
	TopDir     string `json:"top_dir"`
	Compressed bool   `json:"compressed"`
	// Folder reports a folder with the items as files, and Parts the number
	// of files that a split archive was read from.
	Folder bool `json:"folder,omitempty"`
	Parts  int  `json:"parts,omitempty"`
	// Version is the content of the archive's version file, on one line.
	Version string `json:"version,omitempty"`

	Account   Account      `json:"account"`
	Domains   []Domain     `json:"domains"`
	Zones     []Zone       `json:"dns_zones"`
	Mail      Mail         `json:"mail"`
	Databases Databases    `json:"databases"`
	TLS       []TLS        `json:"tls"`
	FTP       []FTPAccount `json:"ftp"`
	// CronJobs counts the account's cron jobs. The lines are not kept:
	// they can hold passwords.
	CronJobs int `json:"cron_jobs"`
	// SSHKeys counts the keys in the account's authorized_keys file.
	SSHKeys int `json:"ssh_keys"`
	// DKIM lists the domains with a DKIM key.
	DKIM []string `json:"dkim"`
	Home Home     `json:"home"`

	// Items lists every top-level item of the archive and what an import
	// does with it.
	Items    []Item   `json:"items"`
	Warnings []string `json:"warnings"`
}

// Account is the cPanel account, from its account file (cp/USER).
type Account struct {
	User         string    `json:"user"`
	Plan         string    `json:"plan,omitempty"`
	Owner        string    `json:"owner,omitempty"`
	ContactEmail string    `json:"contact_email,omitempty"`
	IP           string    `json:"ip,omitempty"`
	Theme        string    `json:"theme,omitempty"`
	Locale       string    `json:"locale,omitempty"`
	Created      time.Time `json:"created,omitzero"`
	Suspended    bool      `json:"suspended,omitempty"`
	Shell        string    `json:"shell,omitempty"`
	// QuotaBytes is the disk quota; 0 means none or unknown.
	QuotaBytes int64 `json:"quota_bytes,omitempty"`
	// HomePath is the home directory on the source server, such as
	// /home/jdoe. Absolute paths in the archive are made relative to it.
	HomePath string `json:"home_path"`
	// PasswordScheme names the hash of the account's system password (see
	// HashScheme). The hash is not kept here: an import reads it again.
	PasswordScheme string `json:"password_scheme,omitempty"`
}

// DomainKind says how a domain belongs to the account.
type DomainKind string

// Domain kinds, as cPanel names them.
const (
	DomainMain   DomainKind = "main"
	DomainAddon  DomainKind = "addon"
	DomainParked DomainKind = "parked" // an alias of the main domain
	DomainSub    DomainKind = "sub"
	DomainOther  DomainKind = "other" // listed in the account file only
)

// Domain is one of the account's domains.
type Domain struct {
	Name string     `json:"name"`
	Kind DomainKind `json:"kind"`
	// DocumentRoot is relative to the home directory, such as public_html.
	// It is empty for a parked domain, and for a domain whose document root
	// is unknown or outside the home directory (see the warnings).
	DocumentRoot string `json:"document_root,omitempty"`
	PHPVersion   string `json:"php_version,omitempty"`
	// Aliases are the other host names of the site, such as www.
	Aliases []string `json:"aliases,omitempty"`
	// Via is the subdomain that cPanel attaches an addon domain to.
	Via string `json:"via,omitempty"`
	// TLS reports a TLS virtual host for the domain on the source.
	TLS bool `json:"tls,omitempty"`
}

// Zone is a DNS zone file.
type Zone struct {
	Domain string `json:"domain"`
	Bytes  int64  `json:"bytes"`
	// SOA reports that the file has an SOA record.
	SOA bool `json:"soa"`
}

// Mail describes the account's mail.
type Mail struct {
	Accounts      []MailAccount `json:"accounts"`
	Forwarders    []Forwarder   `json:"forwarders"`
	DomainAliases []DomainAlias `json:"domain_aliases"`
	// FilterDomains lists the domains with an Exim filter file. Filters are
	// shown for review, not imported.
	FilterDomains []string `json:"filter_domains"`
	// Autoresponders counts the addresses with an autoresponder.
	Autoresponders int `json:"autoresponders"`
	// DefaultMailboxBytes is the size of the account's own mailbox, which
	// collects mail for the system user, and DefaultMessages how many it has.
	DefaultMailboxBytes int64 `json:"default_mailbox_bytes"`
	DefaultMessages     int64 `json:"default_messages"`
	// Format is how messages are kept: "maildir", a file for each, or "mdbox".
	Format string `json:"format,omitempty"`
}

// MailAccount is a mailbox.
type MailAccount struct {
	Address string `json:"address"`
	// QuotaBytes is the mailbox quota; 0 means none.
	QuotaBytes     int64  `json:"quota_bytes,omitempty"`
	PasswordScheme string `json:"password_scheme"`
	MailboxBytes   int64  `json:"mailbox_bytes"`
	MailboxFiles   int64  `json:"mailbox_files"`
	Messages       int64  `json:"messages"`
}

// Forwarder sends mail for an address, or for every other address of a
// domain when From is "*@domain", to its destinations.
type Forwarder struct {
	From string        `json:"from"`
	To   []Destination `json:"to"`
}

// DestinationKind says what a forwarder does with a message.
type DestinationKind string

// Destination kinds.
const (
	DestAddress     DestinationKind = "address"     // another address
	DestLocal       DestinationKind = "local"       // a system user's mailbox
	DestFail        DestinationKind = "fail"        // refuse with a message
	DestBlackhole   DestinationKind = "blackhole"   // drop silently
	DestAutorespond DestinationKind = "autorespond" // cPanel's autoresponder
	DestPipe        DestinationKind = "pipe"        // run a program: not imported
	DestFile        DestinationKind = "file"        // append to a file: not imported
)

// Destination is one destination of a forwarder.
type Destination struct {
	Kind  DestinationKind `json:"kind"`
	Value string          `json:"value"`
}

// DomainAlias makes every address of From also an address of To.
type DomainAlias struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Databases describes the account's databases.
type Databases struct {
	MySQL      []Database     `json:"mysql"`
	PostgreSQL []Database     `json:"postgresql"`
	Users      []DatabaseUser `json:"users"`
}

// Database is a database dump.
type Database struct {
	Name      string `json:"name"`
	DumpBytes int64  `json:"dump_bytes"`
}

// DatabaseUser is a MySQL user, from the archive's grants (mysql.sql).
type DatabaseUser struct {
	Name           string  `json:"name"`
	Host           string  `json:"host"`
	PasswordScheme string  `json:"password_scheme"`
	Grants         []Grant `json:"grants"`
}

// Grant gives a user privileges on one database.
type Grant struct {
	Database   string   `json:"database"`
	Privileges []string `json:"privileges"`
}

// TLS is a certificate installed for a domain on the source.
type TLS struct {
	Domain       string    `json:"domain"`
	Names        []string  `json:"names"`
	NotAfter     time.Time `json:"not_after"`
	Issuer       string    `json:"issuer"`
	SelfSigned   bool      `json:"self_signed,omitempty"`
	Certificates int       `json:"certificates"`
	Key          bool      `json:"key"`
}

// FTPAccount is an FTP login.
type FTPAccount struct {
	Login string `json:"login"`
	// Home is relative to the account's home directory.
	Home           string `json:"home"`
	PasswordScheme string `json:"password_scheme"`
	// Main reports the account's own login.
	Main bool `json:"main,omitempty"`
}

// Home describes the home directory.
type Home struct {
	Files     int64 `json:"files"`
	Dirs      int64 `json:"dirs"`
	Symlinks  int64 `json:"symlinks"`
	HardLinks int64 `json:"hard_links"`
	Bytes     int64 `json:"bytes"`
	// AbsoluteLinks counts symbolic links with an absolute target, which
	// names a path on the source server.
	AbsoluteLinks int64 `json:"absolute_links"`
	// EscapingLinks counts symbolic links whose relative target leaves the
	// home directory.
	EscapingLinks int64 `json:"escaping_links"`
	// SetIDBits counts files with the set-user-ID or set-group-ID bit,
	// which an import drops.
	SetIDBits int64 `json:"setid_bits"`
	// Special counts device files and named pipes, which an import skips.
	Special      int64  `json:"special"`
	Largest      string `json:"largest,omitempty"`
	LargestBytes int64  `json:"largest_bytes,omitempty"`
}

// Use says what an import does with an item.
type Use string

// Uses of an item.
const (
	UseImport  Use = "import"  // imported
	UseReview  Use = "review"  // shown for a person to decide; not imported as it is
	UseIgnore  Use = "ignore"  // not imported: logs, statistics, caches
	UseUnknown Use = "unknown" // not known to Innkeeper
)

// Item is a top-level item of the archive, such as homedir or mysql.sql.
type Item struct {
	Name    string `json:"name"`
	Use     Use    `json:"use"`
	Entries int64  `json:"entries"`
	Bytes   int64  `json:"bytes"`
}
