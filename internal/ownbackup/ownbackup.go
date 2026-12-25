// SPDX-License-Identifier: AGPL-3.0-only

// Package ownbackup is what the control plane, the agent and a restore agree on
// about the backups of Innkeeper itself (ADR-0028, decision 11). The control
// plane, which may read its database and its key, leaves copies of them in a
// folder. The agent, which is root, adds the server's settings and identity,
// and has all of it backed up.
package ownbackup

import (
	"crypto/rand"
	"errors"
	"path"
	"strings"
	"time"
)

// HandoverDir has a folder for each backup that is being made, named by its ID.
// It is in the control plane's state folder, which only it and root can read.
const HandoverDir = "/var/lib/innkeeper/core/backup"

// What the control plane leaves there, which the backup has under the same
// names in Inside.
const (
	// DatabaseFile is the control plane's database, as pg_dump's archive.
	DatabaseFile = "database.dump"
	// KeyFile is the key-encryption key.
	KeyFile = "kek"
	// InstallationFile says which installation it is: an Installation as JSON.
	InstallationFile = "installation.json"
	// RepositoriesFile lists the projects' repositories with their passwords:
	// Repositories as JSON.
	RepositoriesFile = "repositories.json"
	// ReadmeFile is for people.
	ReadmeFile = "README.txt"
)

// Files are all of them.
var Files = []string{DatabaseFile, KeyFile, InstallationFile, RepositoriesFile, ReadmeFile}

const (
	// Inside is where a backup has all of it.
	Inside = "/innkeeper"
	// SettingsDir, in Inside, is the server's /etc/innkeeper, and IdentityDir
	// what the server proves with that it is itself.
	SettingsDir = "etc"
	IdentityDir = "agent"
)

// Folder is a repository's in a place for backups. ID is a UUID.
func Folder(id string) string { return path.Join("control-plane", id) }

// Format is raised when readers must know of a change.
const Format = 1

// Installation is what a restore must know before it begins.
type Installation struct {
	Format int `json:"format"`
	// Innkeeper is the version that made the backup, and Database that of its
	// database.
	Innkeeper string `json:"innkeeper"`
	Database  int64  `json:"database"`
	PublicURL string `json:"public_url"`
	// Server is the control plane's, and ServerID its node ID.
	Server   string    `json:"server"`
	ServerID string    `json:"server_id"`
	MadeAt   time.Time `json:"made_at"`
	// Repository is where the backup went, as restic has it.
	Repository string `json:"repository"`
	// Projects are those there are, on all servers.
	Projects []Project `json:"projects"`
}

// Project is a hosting account.
type Project struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	UID      uint32 `json:"uid"`
	ServerID string `json:"server_id"`
}

// Present is what is on a server before it is rebuilt: innkeeperd says it.
type Present struct {
	// NodeID is the server's in its installation; empty if it has joined none.
	NodeID string `json:"node_id"`
	// Certificate is its agent's, in DER; empty if it cannot be used.
	Certificate []byte `json:"certificate,omitempty"`
	// Accounts are the Linux users with numbers of hosting accounts.
	Accounts []PresentAccount `json:"accounts"`
}

// PresentAccount is a hosting account on a server.
type PresentAccount struct {
	Name string `json:"name"`
	UID  uint32 `json:"uid"`
	// Held says that its data is still to come back, or that its home is gone:
	// what the server has of it is not the project.
	Held bool `json:"held,omitempty"`
}

// Identity is what a server's agent gets when the server takes the place of a
// node, or goes on as one with a new certificate.
type Identity struct {
	NodeID string `json:"node_id"`
	// Address is where the agent finds the control plane.
	Address string `json:"address"`
	// The certificates and the key are in DER, the key in PKCS #8.
	CA          []byte `json:"ca"`
	Certificate []byte `json:"certificate"`
	Key         []byte `json:"key"`
}

// Repositories lists the projects' repositories.
type Repositories struct {
	Format       int          `json:"format"`
	Repositories []Repository `json:"repositories"`
}

// Repository is a project's, as restic takes it.
type Repository struct {
	Project   string `json:"project"`
	ProjectID string `json:"project_id"`
	// Removed says that the project is gone; another may have its name now.
	Removed     bool   `json:"removed,omitempty"`
	Repository  string `json:"repository"`
	Password    string `json:"password"`
	AccessKeyID string `json:"access_key_id,omitempty"`
}

// A recovery key is 160 random bits, as eight groups of four letters and
// digits. The alphabet has none that look alike (Crockford's base 32), as people
// may type it from paper.
const (
	keyAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	keyLength   = 32
	keyGroup    = 4
)

// NewKey makes a recovery key.
func NewKey() string {
	b := make([]byte, keyLength)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	for i := range b {
		b[i] = keyAlphabet[b[i]%32]
	}
	return group(string(b))
}

func group(s string) string {
	var parts []string
	for ; s != ""; s = s[keyGroup:] {
		parts = append(parts, s[:keyGroup])
	}
	return strings.Join(parts, "-")
}

// ParseKey reads a recovery key as somebody typed it: small letters, other
// spaces and the letters that the alphabet leaves out are forgiven.
func ParseKey(typed string) (string, error) {
	s := strings.Map(func(r rune) rune {
		switch {
		case r == 'O' || r == 'o':
			return '0'
		case r == 'I' || r == 'i' || r == 'L' || r == 'l':
			return '1'
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case strings.ContainsRune(" \t\r\n-\u2010\u2011\u2012\u2013\u00a0", r):
			return -1
		}
		return r
	}, typed)
	if len(s) != keyLength || strings.Trim(s, keyAlphabet) != "" {
		return "", errors.New("this is not a recovery key: it has eight groups of four letters and digits")
	}
	return group(s), nil
}
