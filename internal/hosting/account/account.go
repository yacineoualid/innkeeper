// SPDX-License-Identifier: AGPL-3.0-only

// Package account holds the rules for hosting accounts that the control
// plane and the agent both check (ADR-0005, ADR-0013). It has no
// dependencies, so the agent can use it.
package account

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
)

// Kind is the kind of hosting accounts in a node's desired state.
const Kind = "account"

const (
	// MinUID and MaxUID bound the reserved range of account UIDs.
	MinUID = 100000
	MaxUID = 199999
	// HomeBase is the directory that holds account homes.
	HomeBase = "/home"
	// Shell is every account's login shell: ik-cage, the cage itself, so
	// that every login of the account runs in it (ADR-0024).
	Shell = "/usr/libexec/innkeeper/ik-cage"
	// Group is the system group every account is in, which the sshd
	// drop-in for accounts matches (ADR-0024).
	Group = "innkeeper-accounts"
	// HomeMode is the permission of an account's home directory on a server
	// without web servers.
	HomeMode = 0o750
	// WebGroup is the group of the web servers' users: the edge, Apache
	// and NGINX (ADR-0017). Homes and sites' directories have it.
	WebGroup = "innkeeper-web"
	// WebHomeMode is the permission of a home directory where WebGroup
	// exists: the web servers may pass through it, and see nothing else.
	WebHomeMode = 0o710
)

// Limit ranges and defaults.
const (
	MinCPUPercent     = 10
	MaxCPUPercent     = 6400
	DefaultCPUPercent = 100

	MiB                = 1 << 20
	MinMemoryBytes     = 128 * MiB
	MaxMemoryBytes     = 256 << 30
	DefaultMemoryBytes = 1 << 30

	MinProcesses     = 10
	MaxProcesses     = 10000
	DefaultProcesses = 100

	// Less has too few files for most sites. No limit is 0, and the default.
	MinDiskBytes = 256 * MiB
	MaxDiskBytes = 1 << 50
	// BytesPerFile is the disk space for which an account may have one file, as
	// ext4 has them: whoever has a limit cannot use up the disk's files instead.
	BytesPerFile = 16 << 10
)

// OldHomesDir has a file for each account whose home was elsewhere on the server
// that it comes from, with that path (ADR-0060, decision 7). The cage shows the
// home there, too. Only root writes it, and it is no secret.
const OldHomesDir = "/etc/innkeeper/homes"

var oldHomeRE = regexp.MustCompile(`^/home[0-9]{0,2}/[a-z][a-z0-9_-]{0,31}$`)

// CheckOldHome reports why an account's home cannot be shown at a place where it
// was before. An empty one is nowhere.
func CheckOldHome(name, oldHome string) error {
	if oldHome == "" {
		return nil
	}
	if !oldHomeRE.MatchString(oldHome) {
		return errors.New("an old home is a path such as /home/anna or /home2/anna")
	}
	if oldHome == Home(name) {
		return errors.New("the old home is where the home is now")
	}
	return nil
}

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9]{2,15}$`)

// reserved are names that system users, services and well-known mail roles
// use. Names with other characters (such as www-data) cannot be account
// names anyway.
var reserved = []string{
	"abuse", "adm", "admin", "administrator", "all", "apache", "audio", "avahi", "backup", "bin", "bind",
	"cdrom", "chrony", "clamav", "cpanel", "daemon", "dbus", "dialout", "disk", "docker", "dovecot", "floppy",
	"ftp", "games", "gnats", "group", "halt", "hostmaster", "httpd", "innkeeper", "irc", "kmem", "list", "lock",
	"lxd", "mail", "mailman", "man", "mariadb", "messagebus", "mysql", "named", "news", "nginx", "nobody",
	"nogroup", "nscd", "ntp", "operator", "plugdev", "podman", "polkitd", "postfix", "postgres", "postmaster",
	"proxy", "redis", "root", "rpc", "rpcuser", "rspamd", "shadow", "shutdown", "sshd", "staff", "sudo", "support",
	"sync", "sys", "syslog", "systemd", "tape", "test", "tss", "tty", "unbound", "users", "utmp", "uucp", "valkey",
	"video", "voice", "webmaster", "wheel", "www", "wwwrun",
}

// ErrReservedName is returned for a name that the system or a service uses.
var ErrReservedName = errors.New("this name is reserved for the system")

// CheckName reports whether name can be an account's Linux user name: 3 to
// 16 characters, a lowercase letter then lowercase letters and digits, and
// not reserved.
func CheckName(name string) error {
	if !nameRE.MatchString(name) {
		return errors.New("use 3 to 16 lowercase letters and digits, starting with a letter")
	}
	if slices.Contains(reserved, name) {
		return ErrReservedName
	}
	return nil
}

// CheckUID reports whether uid is in the reserved range.
func CheckUID(uid uint32) error {
	if uid < MinUID || uid > MaxUID {
		return fmt.Errorf("UID %d is outside the range for accounts (%d to %d)", uid, MinUID, MaxUID)
	}
	return nil
}

// Home is the home directory of the account with this name.
func Home(name string) string { return path.Join(HomeBase, name) }
