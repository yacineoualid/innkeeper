// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"fmt"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/statuspage"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// guideURL is where the guide says what to do with a recovery kit.
const guideURL = "https://github.com/yacineoualid/innkeeper/blob/main/docs/admin/recovery.md"

// installerURL is the installer of the latest release (ADR-0015).
const installerURL = "https://github.com/yacineoualid/innkeeper/releases/latest/download/install.sh"

// kitFacts are what a recovery kit says.
type kitFacts struct {
	url, server string
	at          time.Time
	// by is who took it; empty for the command line.
	by              string
	key, repository string
	place           db.BackupPlace
	// status is where the status page is at another provider, if it is.
	status *db.StatusPlace
}

// recoveryKit writes the recovery kit. Somebody reads it on the worst day of
// their server, perhaps from paper and years later: it needs neither Innkeeper
// nor the guide.
func recoveryKit(f kitFacts) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("INNKEEPER RECOVERY KIT")
	line("")
	line("For       %s", f.url)
	if f.server != "" {
		line("Server    %s", f.server)
	}
	made := f.at.Format("2 January 2006")
	if f.by != "" {
		made += ", by " + f.by
	}
	line("Made      %s", made)
	line("")
	line("With this file, the backups can be opened when the server is lost. Without")
	line("it, nobody can open them: not even the makers of Innkeeper.")
	line("")
	line("Keep it away from the server, such as in a password manager, or on paper in")
	line("a safe place. Whoever has it and can reach the backups can read everything:")
	line("all projects, their databases and their passwords.")
	line("")
	line("")
	line("RECOVERY KEY")
	line("")
	line("    %s", f.key)
	line("")
	line("It has no letters I, L, O and U. What looks like one is a 1 or a 0.")
	line("")
	line("")
	line("WHERE THE BACKUPS ARE")
	line("")
	if f.place.Kind == placeS3 {
		line("In S3-compatible storage:")
		line("")
		line("    Endpoint     %s", f.place.Endpoint)
		if f.place.Region != "" {
			line("    Region       %s", f.place.Region)
		}
		line("    Bucket       %s", f.place.Bucket)
		line("    Access key   %s", f.place.AccessKeyID)
		line("")
		line("The access key's secret is not in this file. If you do not have it, make a")
		line("new key at the provider that may read the bucket.")
	} else {
		line("In a directory of the server:")
		line("")
		line("    %s", f.place.Directory)
		line("")
		line("If its disk is in another computer now, the paths below begin with where it")
		line("is mounted there.")
		if f.place.SameDisk {
			line("")
			line("It is on the same disk as the projects. If that disk is lost, so are the")
			line("backups, and this file does not help.")
		}
	}
	line("")
	line("Innkeeper's own backup:")
	line("")
	line("    %s", f.repository)
	line("")
	line("")
	line("TO REBUILD THE SERVER")
	line("")
	line("On a new server with Ubuntu 24.04 or AlmaLinux 9, with this file in kit.txt:")
	line("")
	line("    curl -fsSLO %s", installerURL)
	line("    sudo bash install.sh --restore kit.txt")
	line("")
	if f.place.Kind != placeS3 {
		line("If the backups are in another directory there, such as /mnt/disk, add:")
		line("")
		line("    --backups /mnt/disk")
		line("")
	}
	line("That installs Innkeeper, and puts it back with all its projects. It shows what")
	line("comes back, and asks before it changes anything.")
	line("")
	line("")
	if p := f.status; p != nil {
		line("TO TELL YOUR CUSTOMERS")
		line("")
		line("Your status page is at another provider. While the server says nothing, it says")
		line("so by itself:")
		line("")
		line("    Page         %s%s", p.Address, statuspage.IndexFile)
		line("    Endpoint     %s", p.Endpoint)
		line("    Bucket       %s", p.Bucket)
		line("")
		line("To say more there, write a file note.txt, and put it into that bucket on the")
		line("provider's own page, beside index.html. Visitors read it within a minute. To")
		line("change it, put the changed file there.")
		line("")
		line("")
	}
	line("HOW TO OPEN THE BACKUPS WITHOUT INNKEEPER")
	line("")
	line("With restic (https://restic.net), version 0.14 or later, on any computer:")
	line("")
	if f.place.Kind == placeS3 {
		line("    export AWS_ACCESS_KEY_ID=%s", shellWord(f.place.AccessKeyID))
		line("    export AWS_SECRET_ACCESS_KEY=...")
		if f.place.Region != "" {
			line("    export AWS_DEFAULT_REGION=%s", shellWord(f.place.Region))
		}
	}
	line("    restic -r %s restore latest --target innkeeper-backup", shellWord(f.repository))
	line("")
	line("restic asks for a password: the recovery key, with its hyphens. The folder")
	line("innkeeper-backup then has Innkeeper's database, its keys and settings, and")
	line("in repositories.json the passwords of all projects' backups. README.txt in")
	line("it says more.")
	line("")
	line("The guide: %s", guideURL)
	return b.String()
}

// shellWord quotes a word for a shell if it must be.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:@%+=,") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// readme goes into each backup of Innkeeper itself.
const readme = `This is a backup of Innkeeper itself. KEEP IT SECRET: with it, everything that
Innkeeper knows can be read.

database.dump       Its database, for pg_restore
kek                 The key that opens the secrets in the database
etc                 The settings of its services, /etc/innkeeper on the server
agent               What the server proves with that it is itself,
                    /var/lib/innkeeper/agent on the server
installation.json   Which installation it is, and which version made this
repositories.json   The projects' backups: where they are, and their passwords

To look into a project's backups with restic (https://restic.net), take its
"repository" and "password" from repositories.json:

    export RESTIC_REPOSITORY=... RESTIC_PASSWORD=...
    restic snapshots
    restic restore latest --target project

For a bucket, also set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY.

The guide: ` + guideURL + "\n"
