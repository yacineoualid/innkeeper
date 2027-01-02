// SPDX-License-Identifier: AGPL-3.0-only

package lately

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/audit"
)

// leftOut are the actions about projects and customers that nobody reads under "Lately", and why.
var leftOut = map[string]string{
	audit.ActionCustomerNoted:  "what those who look after them keep in mind is not theirs to read here",
	audit.ActionAccountRemoved: "the project is gone", audit.ActionAccountLeaving: "its page says it", audit.ActionAccountKept: "its page says it",
	audit.ActionLockedSiteOpened: "nothing changed", audit.ActionTerminalClosed: "it was told when it was opened", audit.ActionLookEnded: "it was told when it began",
	audit.ActionAppInstalled: "it was told when the site was added", audit.ActionAppInstallRetried: "as above",
	audit.ActionWordPressCopied: "as above, and the copy itself says that it is there",
	audit.ActionClosingHoles:    "the host's own", audit.ActionFTPConnectionEnded: "nothing changed", audit.ActionProcessBuildStopped: "nothing changed",
	audit.ActionBackupAccessShown: "the host's own, on the server", audit.ActionProjectReleased: "the project is gone",
	audit.ActionBackupsDeleting: "the project is gone", audit.ActionBackupsDeleted: "the project is gone",
	audit.ActionZoneLeaving:   "a step on the way to another entry",
	audit.ActionArchiveLooked: "the host's own", audit.ActionArchiveDeleted: "the host's own", audit.ActionMoveTriedAgain: "a step on the way",
	audit.ActionMoveCompared: "a step on the way", audit.ActionComparisonAccepted: "a step on the way",
	audit.ActionSwitchWanted: "the page of the move says it", audit.ActionSwitchCancelled: "as above", audit.ActionSwitchReady: "as above",
	audit.ActionSwitchedOver: "as above", audit.ActionSwitchLedAgain: "as above", audit.ActionSwitchedBack: "as above", audit.ActionSwitchFailed: "as above",
	audit.ActionSwitchesGoOn: "the host's own", audit.ActionSwitchLetterSent: "they have the letter", audit.ActionBringSettingsChanged: "the host's own",
	audit.ActionAccountsQueued: "the host's own", audit.ActionChangesQueued: "the host's own",
	audit.ActionCustomerCreated: "nobody was there yet", audit.ActionCustomerRemoved: "they are gone", audit.ActionCustomerKnown: "the host's own",
	audit.ActionCustomerNew: "the host's own", audit.ActionCustomerBrand: "the host's own", audit.ActionCustomerPlaces: "the page of the project says it",
	audit.ActionOwnBackupStarted: "the host's own", audit.ActionRecoveryKitTaken: "the host's own", audit.ActionInnkeeperRestored: "the host's own",
}

// ours are the parts of Innkeeper that write entries about projects and customers' people.
var ours = regexp.MustCompile(`^(hosting|mail|zones|backup|moves|people|customer|customers)\.`)

func TestEveryActionIsToldOrLeftOut(t *testing.T) {
	src, err := os.ReadFile("../audit/audit.go")
	if err != nil {
		t.Fatal(err)
	}
	all := regexp.MustCompile(`(?m)^\tAction\w+\s+= "([a-z_]+\.[a-z_]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(all) < 300 {
		t.Fatalf("only %d actions found", len(all))
	}
	told := Told(false)
	for _, m := range all {
		action := m[1]
		_, out := leftOut[action]
		in := slices.Contains(told, action)
		if in && out {
			t.Errorf("%s is told and left out", action)
		}
		if !in && !out && ours.MatchString(action) && !strings.HasPrefix(action, "moves.old_server_") {
			t.Errorf("%s is neither told in sayings nor named in leftOut: decide whether a customer should read of it", action)
		}
	}
}

func TestWords(t *testing.T) {
	for _, c := range []struct {
		action            string
		d                 details
		what, brief, more string
	}{
		{audit.ActionAccountCreated, details{"name": "tulips", "plan": "Medium"}, "made this project", "", "Its plan is Medium"},
		{audit.ActionAccountUpdated, details{"plan": "Medium", "disk_bytes": "21474836480", "old_disk_bytes": "10737418240"}, "gave you more room", "", "Its plan is Medium, with 20 GB of space"},
		{audit.ActionAccountUpdated, details{"disk_bytes": "10737418240", "old_disk_bytes": "21474836480"}, "changed what this project may use", "", "10 GB of space"},
		{audit.ActionAccountUpdated, details{"disk_bytes": "none", "old_disk_bytes": "21474836480"}, "gave you more room", "", ""},
		{audit.ActionAccountUpdated, details{"processes": "300", "old_processes": "200", "plan": ""}, "changed what this project may use", "", ""},
		{audit.ActionAccountSuspended, details{"reason": "a bill is late"}, "switched this project off", "", "A bill is late"},
		{audit.ActionAccountResumed, details{"stays_suspended": "staff"}, "", "", ""},
		{audit.ActionSiteCreated, details{"name": "shop", "catalog": "wordpress, revision 3"}, "added the site shop", "", "With WordPress"},
		{audit.ActionSiteUpdated, details{"name": "shop", "php": "8.4"}, "changed what shop runs on", "", "PHP 8.4"},
		{audit.ActionSiteWatched, details{"name": "shop", "watched": "false"}, "had its server no longer ask whether it works: shop", "", ""},
		{audit.ActionSiteCacheChanged, details{"name": "shop", "seconds": "0"}, "turned off fast pages for shop", "", ""},
		{audit.ActionDomainTaken, details{"domain": "a.example", "site": "shop"}, "a.example is no longer with shop", "", "Somebody else has shown that it is theirs"},
		{audit.ActionWordPressUpdated, details{"name": "shop", "plugins": "woocommerce, contact-form-7"}, "updated WooCommerce and Contact Form 7 in shop", "updated 2 plugins", ""},
		{audit.ActionWordPressUpdated, details{"name": "shop", "core": "yes"}, "updated WordPress in shop", "updated WordPress", ""},
		{audit.ActionWordPressTried, details{"name": "shop", "core": "yes", "plugins": "woocommerce"}, "began to try updates on a copy of shop", "began to try updates", "2 things"},
		{audit.ActionWordPressTried, details{"name": "shop", "plugins": "woocommerce"}, "began to try updates on a copy of shop", "began to try updates", "WooCommerce"},
		{audit.ActionWordPressCare, details{"name": "shop", "at_night": "on"}, "turned on updates at night for shop", "turned on updates at night", "They are tried on a copy first"},
		{audit.ActionWordPressCare, details{"name": "shop", "at_night": "off"}, "turned off updates at night for shop", "turned off updates at night", ""},
		{audit.ActionWordPressUpdated, details{"name": "shop", "translations": "yes"}, "updated the translations in shop", "updated the translations", ""},
		{audit.ActionWordPressUpdated, details{"name": "shop", "core": "yes", "plugins": "a, b, c, d, e, f, and 9 more", "themes": "g"}, "updated 17 things in shop", "updated 17 things", "WordPress, A, B, C, D, E and 11 more"},
		{audit.ActionMailboxCreated, details{"address": "orders@tulips.example"}, "added the mailbox orders@tulips.example", "added the mailbox orders@", ""},
		{audit.ActionMailAddressSaved, details{"address": "info@tulips.example", "to": "anna@tulips.example"}, "changed where mail to info@tulips.example goes", "changed where mail to info@ goes", "To anna@tulips.example"},
		{audit.ActionFileWritten, details{"path": "sites/shop/public/wp-content/themes/tulips/functions.php"}, "changed functions.php", "", "In sites/shop/public/wp-content/themes/tulips"},
		{audit.ActionFileRenamed, details{"from": "a/old.txt", "to": "a/new.txt"}, "renamed old.txt to new.txt", "", "In a"},
		{audit.ActionFileRenamed, details{"from": "a/x.txt", "to": "b/x.txt"}, "moved x.txt", "", "In b"},
		{audit.ActionFileDeleted, details{"path": "notes.txt"}, "deleted notes.txt", "", ""},
		{audit.ActionLookBegan, details{"reason": "Mail does not arrive"}, "looked at your panel", "", "“Mail does not arrive”. Whoever looks can change nothing"},
		{audit.ActionPersonInvited, details{"email": "tom@example.com", "role": "member"}, "invited tom@example.com", "", "They may change everything in the projects"},
	} {
		got := sayings[c.action].tell(c.d)
		if got.what != c.what || got.brief != c.brief || got.more != c.more {
			t.Errorf("%s, %v:\n%q, %q, %q", c.action, c.d, got.what, got.brief, got.more)
		}
	}
	// Whatever is missing, nothing breaks, and it is in the past for "you" as well as for a name.
	for action, s := range sayings {
		if got := s.tell(details{}); strings.HasPrefix(got.what, "has ") || strings.HasSuffix(got.what, ".") || got.what != strings.TrimLeft(got.what, " ") && !s.nobody {
			t.Errorf("%s: %q", action, got.what)
		}
	}
}
