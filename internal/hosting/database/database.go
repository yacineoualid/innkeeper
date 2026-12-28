// SPDX-License-Identifier: AGPL-3.0-only

// Package database holds the rules for databases and their users that the
// control plane and the agent both check (ADR-0023): names, engines,
// presets, and the verifiers that engines check passwords against. It has
// no dependencies, so the agent can use it.
package database

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // MariaDB's mysql_native_password is SHA-1 based; PHP cannot use its other plugins
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// Kinds in a node's desired state.
const (
	Kind     = "database"
	UserKind = "database_user"
	// ToolsKind is the database tools of a node, one per node.
	ToolsKind = "database_tools"
)

// Engines.
const (
	MariaDB    = "mariadb"
	PostgreSQL = "postgresql"
)

// Presets: what a user may do in a database.
const (
	PresetAll       = "all"
	PresetReadWrite = "read_write"
	PresetReadOnly  = "read_only"
)

// Where sites and apps on the server connect (ADR-0023, decision 2).
const (
	// MariaDBHost is MariaDB's socket for PHP, and loopback for others.
	MariaDBHost = "localhost"
	MariaDBPort = 3306
	// PostgreSQLHost is loopback; the socket is in /run/postgresql.
	PostgreSQLHost = "127.0.0.1"
	// PostgreSQLPort is the sites' own cluster, apart from the control
	// plane's on 5432 (ADR-0023, Q2).
	PostgreSQLPort = 5433
)

// User is a database user as its server must have it.
type User struct {
	// Name is the full name, such as alice_app.
	Name string
	// Verifier is what the engine checks the password against.
	Verifier        string
	ConnectionLimit uint32
	// Grants maps the full names of the account's databases to presets.
	Grants map[string]string
}

// Connection is an open connection to a database server, or another process that
// works on its question.
type Connection struct {
	// ID ends it, with a Watcher's End. A higher one is newer.
	ID uint64
	// Task is the thread or the process that works for it on the server.
	Task int
	// User and Database are their full names; Database may be empty.
	User, Database string
	// Running is for how long it works on a question already; 0 if it does not.
	Running time.Duration
	// Helper says that it is no connection of its own, but helps another.
	Helper bool
}

// Watcher looks at a server's connections again and again, over a session of its
// own.
type Watcher interface {
	// Look returns the connections of projects' and temporary users.
	Look(ctx context.Context) ([]Connection, error)
	// Refused returns how many connections the server has refused since it was
	// started, whoever asked and for whatever reason; false if it does not say.
	Refused(ctx context.Context) (n uint64, ok bool, err error)
	// End closes connections, those that are still there.
	End(ctx context.Context, ids []uint64) error
	Close()
}

// Account is the account that a connection is for, or empty. A temporary user
// works for the account whose database it uses.
func (c Connection) Account() string {
	name := c.User
	if strings.HasPrefix(name, "ik_") {
		name = c.Database
	}
	acct, _, ok := strings.Cut(name, "_")
	if !ok || !fullRE.MatchString(name) {
		return ""
	}
	return acct
}

// Temporary users let a database tool sign in for a while (ADR-0023,
// decision 7). Their names carry when they expire, so the agent can drop
// them after a restart, and start with ik_, which no account's names do:
// account names have at least three characters and no underscore.
const (
	TemporaryPrefix = "ik_tmp_"
	// TemporaryLifetime is how long a temporary user works.
	TemporaryLifetime = time.Hour
	// TemporaryConnectionLimit bounds a tool's connections.
	TemporaryConnectionLimit = 10
)

// OwnerPrefix starts the names of the users that own what is in MariaDB's
// databases (ADR-0028, decision 8). Nobody signs in as one.
const OwnerPrefix = "ik_own_"

// OwnerName names the user that owns what is in a MariaDB database.
func OwnerName(db string) string { return OwnerPrefix + db }

var temporaryRE = regexp.MustCompile(`^ik_tmp_([0-9]{10})_[0-9a-f]{16}$`)

// TemporaryName names a temporary user that expires at a time.
func TemporaryName(expires time.Time) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return fmt.Sprintf("%s%010d_%s", TemporaryPrefix, expires.Unix(), hex.EncodeToString(b))
}

// TemporaryExpiry reports when a temporary user expires, and false if the
// name is not a temporary user's.
func TemporaryExpiry(name string) (time.Time, bool) {
	m := temporaryRE.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}

// ToolsHost is the host name of a server's database tools: a host of
// their own, never the panel's, on the server's sslip.io name until the
// project has its domain (ADR-0023, decision 7). Empty without a public
// IPv4 address.
func ToolsHost(ipv4 string) string {
	a, err := netip.ParseAddr(ipv4)
	if err != nil || !a.Is4() {
		return ""
	}
	return "db." + strings.ReplaceAll(a.String(), ".", "-") + "." + site.PreviewZone
}

// ToolPath is the sign-on page of an engine's tool: phpMyAdmin for
// MariaDB, Adminer for PostgreSQL.
func ToolPath(engine string) string {
	if engine == PostgreSQL {
		return "/adminer/signon.php"
	}
	return "/phpmyadmin/signon.php"
}

// ToolName is the name of an engine's tool.
func ToolName(engine string) string {
	if engine == PostgreSQL {
		return "Adminer"
	}
	return "phpMyAdmin"
}

// DefaultConnectionLimit is how many connections a user may have open at
// once.
const DefaultConnectionLimit = 20

// PasswordLength is the length of generated passwords: 24 letters and
// digits, about 143 bits.
const PasswordLength = 24

var (
	partRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	// Those that come from other servers keep their names, which have more
	// (ADR-0060).
	fullRE = regexp.MustCompile(`^[a-z][a-z0-9]{2,15}_[A-Za-z0-9][A-Za-z0-9_-]{0,45}$`)

	mariaDBVerifierRE  = regexp.MustCompile(`^\*[0-9A-F]{40}$`)
	postgresVerifierRE = regexp.MustCompile(`^SCRAM-SHA-256\$[1-9][0-9]{3,6}:[A-Za-z0-9+/]+={0,2}\$[A-Za-z0-9+/]{43}=:[A-Za-z0-9+/]{43}=$`)
)

// CheckName reports whether part can follow the project's name and an
// underscore in a database's or user's name: 1 to 32 lowercase letters,
// digits and underscores, starting with a letter.
func CheckName(part string) error {
	if !partRE.MatchString(part) {
		return errors.New("use 1 to 32 lowercase letters, digits and underscores, starting with a letter")
	}
	return nil
}

// MaxPart is how long the part after the project's name can be of a name that
// comes from another server, and maxFull how long the whole: PostgreSQL's names
// have no more.
const (
	MaxPart = 46
	maxFull = 63
)

// FullName is a database's or user's name on the server, such as
// alice_shop. It fits both engines: at most 63 characters.
func FullName(accountName, part string) string { return accountName + "_" + part }

// reserved are names that the engines keep for themselves and that an
// account's prefix could otherwise spell, such as an account named
// performance with a database named schema.
var reserved = []string{"information_schema", "performance_schema"}

// CheckFullName reports whether name is a valid name of one of the
// account's databases or users. The agent checks every name it gets.
func CheckFullName(accountName, name string) error {
	if err := account.CheckName(accountName); err != nil {
		return err
	}
	if !fullRE.MatchString(name) || len(name) > maxFull || !strings.HasPrefix(name, accountName+"_") {
		return fmt.Errorf("%q is not a name of the account %s", name, accountName)
	}
	if slices.Contains(reserved, strings.ToLower(name)) {
		return fmt.Errorf("%s is the database server's own name", name)
	}
	return nil
}

// CheckEngine reports whether e is an engine.
func CheckEngine(e string) error {
	if e != MariaDB && e != PostgreSQL {
		return fmt.Errorf("unknown database engine %q", e)
	}
	return nil
}

// CheckPreset reports whether p is a preset.
func CheckPreset(p string) error {
	switch p {
	case PresetAll, PresetReadWrite, PresetReadOnly:
		return nil
	}
	return fmt.Errorf("unknown preset %q", p)
}

// GeneratePassword returns a random password of PasswordLength letters and
// digits, which can go in a URL or a settings file as it is.
func GeneratePassword() string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	const accept = 256 - 256%len(alphabet) // keeps each letter equally likely
	out := make([]byte, 0, PasswordLength)
	buf := make([]byte, 2*PasswordLength)
	for len(out) < PasswordLength {
		_, _ = rand.Read(buf) // never fails (crypto/rand)
		for _, b := range buf {
			if int(b) < accept && len(out) < PasswordLength {
				out = append(out, alphabet[int(b)%len(alphabet)])
			}
		}
	}
	return string(out)
}

// Verifier returns what engine checks password against: a
// mysql_native_password hash for MariaDB, a SCRAM-SHA-256 verifier for
// PostgreSQL. Neither can be turned back into the password.
func Verifier(engine, password string) (string, error) {
	switch engine {
	case MariaDB:
		return mariaDBVerifier(password), nil
	case PostgreSQL:
		salt := make([]byte, 16)
		_, _ = rand.Read(salt)
		return postgresVerifier(password, salt, 4096)
	}
	return "", CheckEngine(engine)
}

// CheckVerifier reports whether v has the form engine expects. The agent
// checks it before it puts it in a statement.
func CheckVerifier(engine, v string) error {
	re := mariaDBVerifierRE
	if engine == PostgreSQL {
		re = postgresVerifierRE
	} else if err := CheckEngine(engine); err != nil {
		return err
	}
	if !re.MatchString(v) {
		return fmt.Errorf("not a %s password verifier", engine)
	}
	return nil
}

// mariaDBVerifier is MariaDB's PASSWORD(): an asterisk, then
// SHA1(SHA1(password)) in upper-case hex.
func mariaDBVerifier(password string) string {
	first := sha1.Sum([]byte(password)) //nolint:gosec // the mysql_native_password format
	second := sha1.Sum(first[:])        //nolint:gosec // the mysql_native_password format
	return "*" + strings.ToUpper(hex.EncodeToString(second[:]))
}

// postgresVerifier is PostgreSQL's SCRAM-SHA-256 verifier (RFC 5802, RFC
// 7677): SCRAM-SHA-256$iterations:salt$StoredKey:ServerKey. Generated
// passwords are ASCII letters and digits, which SASLprep leaves as they
// are.
func postgresVerifier(password string, salt []byte, iterations int) (string, error) {
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", fmt.Errorf("derive the SCRAM key: %w", err)
	}
	clientKey := hmacSHA256(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	serverKey := hmacSHA256(salted, "Server Key")
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iterations, b64(salt), b64(storedKey[:]), b64(serverKey)), nil
}

func hmacSHA256(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}
