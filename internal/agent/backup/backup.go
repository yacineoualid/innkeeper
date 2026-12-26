// SPDX-License-Identifier: AGPL-3.0-only

// Package backup backs projects up with restic (ADR-0028). Its two halves meet
// in a systemd service: the agent, which is root, writes a Task, and the
// service, a user of its own that sees one project's files and nothing else,
// runs restic for it and leaves a Result.
package backup

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
)

const (
	// User runs restic. The agent's package makes it.
	User = "innkeeper-backup"
	// DumpUser runs the engines' programs that copy and load databases. It is
	// another one, as programs of the same user can read each other's
	// environment, and so the password in it.
	DumpUser = "innkeeper-dump"
	// Dir has a folder for each account that was backed up.
	Dir = "/var/lib/innkeeper/backup"
	// CacheDir is where restic keeps what it read of repositories in buckets,
	// by account.
	CacheDir = "/var/cache/innkeeper-backup"
)

// Unit is the service that backs an account up, from the agent's package.
func Unit(acct string) string {
	if acct == Own {
		return ownUnit
	}
	return "innkeeper-backup@" + acct + ".service"
}

// Units matches those of all accounts.
const Units = "innkeeper-backup@*.service"

// What is in an account's folder in Dir. The first three reach the service as
// systemd's credentials, which only it can read, and go when it ends.
const (
	TaskFile     = "task"
	PasswordFile = "password"
	// S3File is in the form of the AWS tools' credentials file. It is empty
	// for a directory.
	S3File = "s3"
	// ConfigDir has ConfigFile, the project's configuration, and ServerFile,
	// what a restore must know of this server.
	ConfigDir  = "config"
	ConfigFile = "project.json"
	ServerFile = "server.json"
	// DatabasesDir has the dumps, by engine.
	DatabasesDir = "databases"
	// OutDir is the service's to write: ResultFile.
	OutDir     = "out"
	ResultFile = "result.json"
	// RepositoryLink leads to the project's folder in a directory.
	RepositoryLink = "repository"
)

// What the service sees (packaging/systemd/innkeeper-backup@.service).
const (
	insideFiles      = "/files"
	insideDatabases  = "/databases"
	insideContainers = "/containers"
	insideMail       = "/mail"
	insideConfig     = "/config"
	insideOwn        = ownbackup.Inside
	insideOut        = "/out"
	insideRepository = "/repository"
)

// Task is what the service is to do. It holds no secrets.
type Task struct {
	ID      string `json:"id"`
	Account string `json:"account"`
	// Repository is restic's name for it: insideRepository, or a bucket's.
	Repository string `json:"repository"`
	// Region is the bucket's; empty to have the storage name it.
	Region  string `json:"region,omitempty"`
	Nightly bool   `json:"nightly,omitempty"`
	Keep    Keep   `json:"keep"`
	Prune   bool   `json:"prune,omitempty"`
	// CheckPart is the tenth of the data to read back, from 1; 0 for none.
	CheckPart uint32 `json:"check_part,omitempty"`
	// Proxy has the agent's variables for the proxy that it reaches the network
	// through, for a bucket; empty for none.
	Proxy []string `json:"proxy,omitempty"`
	// BeforeRestore says that the backup is of the state before a restore. Old
	// ones stay then, as one of them is about to be put back; and this one goes
	// only when Forget names it.
	BeforeRestore bool `json:"before_restore,omitempty"`
	// Forget are snapshots to remove, whatever Keep says.
	Forget []string `json:"forget,omitempty"`
	// Read is what to read from a backup; nil to make one.
	Read *Reading `json:"read,omitempty"`
}

// Keep is how long backups are kept: all of them for Days, then one a week
// for Weeks, then one a month for Months.
type Keep struct {
	Days   uint32 `json:"days"`
	Weeks  uint32 `json:"weeks"`
	Months uint32 `json:"months"`
}

// CheckParts is in how many parts the data is read back.
const CheckParts = 10

// Result is what came of a Task.
type Result struct {
	ID string `json:"id"`
	// Problem says why there is no backup.
	Problem  string `json:"problem,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
	Files    uint64 `json:"files,omitempty"`
	Bytes    uint64 `json:"bytes,omitempty"`
	// Added is what it took in the repository.
	Added uint64 `json:"added,omitempty"`
	// Missing says what could not be read.
	Missing string `json:"missing,omitempty"`
	// WhileRunning says that the project's programs did not stand still, or
	// not until the backup was done.
	WhileRunning bool `json:"while_running,omitempty"`
	// Snapshots are all that the repository has now; nil if they could not be
	// listed.
	Snapshots []string `json:"snapshots,omitempty"`
	// Removed are those that were removed, as they were old or named by Forget.
	Removed []string `json:"removed,omitempty"`
	Stored  uint64   `json:"stored,omitempty"`
	Pruned  bool     `json:"pruned,omitempty"`
	Checked bool     `json:"checked,omitempty"`
	// Damage says what the check found.
	Damage string `json:"damage,omitempty"`
}

// Place is where backups go: a directory of the server, or a bucket.
type Place struct {
	Directory string
	S3        *S3
}

// maxKeep is more than anyone needs, in days, weeks or months.
const maxKeep = 3650

// checkID makes sure that a name from the control plane is a UUID, in its
// usual form, before it is part of a path.
func checkID(id string) error {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return fmt.Errorf("%q is not a UUID", id)
	}
	return nil
}

var passwordForm = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)

// Check checks what the agent was asked before any of it is used.
func Check(id, acct, repository, password string, keep Keep, checkPart uint32, forget ...string) error {
	if account.CheckName(acct) != nil {
		return errors.New("the account name is not valid")
	}
	return check(id, repository, password, keep, checkPart, forget...)
}

func check(id, repository, password string, keep Keep, checkPart uint32, forget ...string) error {
	switch {
	case checkID(id) != nil:
		return errors.New("the backup's ID is not valid")
	case checkID(repository) != nil:
		return errors.New("the repository's ID is not valid")
	case !passwordForm.MatchString(password):
		return errors.New("the repository's password is not valid")
	case keep.Days < 1 || keep.Days > maxKeep || keep.Weeks > maxKeep || keep.Months > maxKeep:
		return errors.New("the time to keep backups is not valid")
	case checkPart > CheckParts:
		return errors.New("the part to check is not valid")
	case slices.ContainsFunc(forget, func(s string) bool { return !snapshotForm.MatchString(s) }):
		return errors.New("a snapshot to remove is not valid")
	}
	return nil
}

// folder is a project's in a place for backups.
func folder(repository string) string { return filepath.Join("projects", repository) }
