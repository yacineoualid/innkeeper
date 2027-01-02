// SPDX-License-Identifier: AGPL-3.0-only

package lately

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	latelyv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/lately/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
)

const (
	sites  = latelyv1.LatelyKind_LATELY_KIND_SITES
	email  = latelyv1.LatelyKind_LATELY_KIND_EMAIL
	files  = latelyv1.LatelyKind_LATELY_KIND_FILES
	people = latelyv1.LatelyKind_LATELY_KIND_PEOPLE
)

// said is an entry in plain words: what somebody did, to stand behind their name.
type said struct {
	what string
	// brief is the same in fewer words; empty if there are none.
	brief string
	more  string
	// paths are the files that it is about.
	paths []string
}

// saying is how entries of one action are told.
type saying struct {
	kind latelyv1.LatelyKind
	// owners says that only a customer's owners read it.
	owners bool
	// nobody says that it stands for itself, as nobody did it.
	nobody bool
	// many is what several in a row are, with their number, such as "added %d mailboxes". Without it, each is told
	// by itself. Those with the same words are told together, whatever they were.
	many string
	// tell puts an entry into words. It returns nothing said if there is nothing to say.
	tell func(d details) said
}

// details are the facts of an entry of the log.
type details map[string]string

func (d details) of(names ...string) string {
	for _, n := range names {
		if v := d[n]; v != "" {
			return v
		}
	}
	return ""
}

// named returns a saying of one thing by its name in the details.
func named(verb string, names ...string) func(details) said {
	return func(d details) said { return said{what: verb + " " + d.of(names...)} }
}

func plain(words string) func(details) said { return func(details) said { return said{what: words} } }

// either tells one of two things by a detail that is true or false.
func either(detail, yes, no string) func(details) said {
	return func(d details) said {
		if d[detail] == "true" {
			return said{what: yes + " " + d.of("name", "site")}
		}
		return said{what: no + " " + d.of("name", "site")}
	}
}

const (
	changedFiles = "changed %d files"
	addedSites   = "added %d sites"
	addedBoxes   = "added %d mailboxes"
	addedBases   = "added %d databases"
	setVariables = "set %d variables"
)

// sayings are the entries that a project's people read, by their action.
var sayings = map[string]saying{
	audit.ActionAccountCreated:   {kind: people, tell: madeProject},
	audit.ActionAccountUpdated:   {kind: people, tell: changedLimits},
	audit.ActionAccountSuspended: {kind: people, tell: func(d details) said { return said{what: "switched this project off", more: sentence(d["reason"])} }},
	audit.ActionAccountResumed: {kind: people, tell: func(d details) said {
		if d["stays_suspended"] != "" {
			return said{}
		}
		return said{what: "switched this project on again"}
	}},
	audit.ActionProjectMoved: {kind: people, owners: true, tell: plain("gave you this project")},

	audit.ActionSiteCreated: {kind: sites, many: addedSites, tell: addedSite},
	audit.ActionSiteRemoved: {kind: sites, tell: named("removed the site", "name")},
	audit.ActionSitePutBack: {kind: sites, tell: named("brought back the site", "name")},
	audit.ActionSiteUpdated: {kind: sites, tell: func(d details) said {
		s := said{what: "changed what " + d["name"] + " runs on"}
		if php := d["php"]; php != "" {
			s.more = "PHP " + php
		}
		return s
	}},
	audit.ActionSiteLocked:       {kind: sites, tell: func(d details) said { return said{what: "closed " + d["name"] + " to visitors"} }},
	audit.ActionSiteUnlocked:     {kind: sites, tell: func(d details) said { return said{what: "opened " + d["name"] + " to visitors again"} }},
	audit.ActionSiteRulesChanged: {kind: sites, tell: named("changed the rules of", "name")},
	audit.ActionSiteCacheChanged: {kind: sites, tell: func(d details) said {
		if d["seconds"] == "0" {
			return said{what: "turned off fast pages for " + d["name"]}
		}
		return said{what: "turned on fast pages for " + d["name"]}
	}},
	audit.ActionSiteWatched:        {kind: sites, tell: either("watched", "had its server ask again whether it works:", "had its server no longer ask whether it works:")},
	audit.ActionSiteSignInsLimited: {kind: sites, tell: either("limited", "turned on the brake for sign-ins at", "turned off the brake for sign-ins at")},
	audit.ActionPathRouteAdded: {kind: sites, tell: func(d details) said {
		return said{what: "had " + d["app"] + " answer " + d["prefix"] + " of " + d["site"]}
	}},
	audit.ActionPathRouteRemoved: {kind: sites, tell: func(d details) said {
		return said{what: "had " + d["site"] + " answer " + d["prefix"] + " itself again"}
	}},
	audit.ActionDomainAdded:   {kind: sites, tell: func(d details) said { return said{what: "added " + d["domains"] + " to " + d["site"]} }},
	audit.ActionDomainRemoved: {kind: sites, tell: func(d details) said { return said{what: "took " + d["domain"] + " away from " + d["site"]} }},
	audit.ActionDomainTaken: {kind: sites, nobody: true, tell: func(d details) said {
		return said{what: d["domain"] + " is no longer with " + d["site"], more: "Somebody else has shown that it is theirs"}
	}},
	audit.ActionDomainProven: {kind: sites, owners: true, tell: func(d details) said { return said{what: "showed that " + d["domain"] + " is yours"} }},

	audit.ActionWordPressSignedIn: {kind: sites, tell: func(d details) said {
		return said{what: "signed in to WordPress of " + d["name"], brief: "signed in to WordPress"}
	}},
	audit.ActionWordPressUpdated: {kind: sites, tell: updatedWordPress},
	audit.ActionSiteFilled:       {kind: sites, tell: named("put files of their own into", "name")},
	audit.ActionWordPressUndone: {kind: sites, tell: func(d details) said {
		return said{what: "put WordPress of " + d["name"] + " back to before its last change", brief: "undid an update"}
	}},
	audit.ActionWordPressTried: {kind: sites, tell: func(d details) said {
		u := updatedWordPress(d)
		return said{what: "began to try updates on a copy of " + d["name"], brief: "began to try updates", more: sentence(strings.TrimPrefix(u.brief, "updated "))}
	}},
	audit.ActionWordPressCare: {kind: sites, tell: func(d details) said {
		if d["closes_holes"] == "on" && d["at_night"] != "on" {
			return said{what: "had known holes in " + d["name"] + " closed by themselves", brief: "had known holes closed by themselves", more: "Updates at night are off"}
		}
		if d["at_night"] == "on" {
			return said{what: "turned on updates at night for " + d["name"], brief: "turned on updates at night", more: "They are tried on a copy first"}
		}
		return said{what: "turned off updates at night for " + d["name"], brief: "turned off updates at night"}
	}},
	audit.ActionWordPressBrought: {kind: sites, tell: func(d details) said {
		return said{what: "brought changes from the copy " + d["copy"] + " to " + d["name"], brief: "brought changes from a copy", more: things(d["changes"])}
	}},
	audit.ActionWordPressTurnedOff: {kind: sites, tell: func(d details) said {
		return said{what: "turned plugins off in " + d["name"], brief: "turned plugins off", more: d["plugins"]}
	}},
	audit.ActionWordPressMoved: {kind: sites, tell: func(d details) said {
		return said{what: "moved WordPress of " + d["name"] + " to its address", brief: "moved WordPress to its address", more: d.of("domain", "to")}
	}},

	audit.ActionDatabaseCreated:       {kind: sites, many: addedBases, tell: named("added the database", "name")},
	audit.ActionDatabaseRemoved:       {kind: sites, tell: named("removed the database", "name")},
	audit.ActionDatabaseUserCreated:   {kind: sites, tell: named("added the database user", "name")},
	audit.ActionDatabaseUserRemoved:   {kind: sites, tell: named("removed the database user", "name")},
	audit.ActionDatabaseGrantsChanged: {kind: sites, tell: named("changed what may be done by the database user", "name")},
	audit.ActionDatabasePasswordReset: {kind: sites, tell: func(d details) said { return said{what: "gave the database user " + d["name"] + " a new password"} }},
	audit.ActionDatabaseToolOpened: {kind: sites, tell: func(d details) said {
		return said{what: "opened the databases in " + d["tool"], brief: "opened the databases"}
	}},
	audit.ActionProcessCreated:        {kind: sites, tell: named("added the app", "name")},
	audit.ActionProcessUpdated:        {kind: sites, tell: named("changed the app", "name")},
	audit.ActionProcessRemoved:        {kind: sites, tell: named("removed the app", "name")},
	audit.ActionProcessStarted:        {kind: sites, tell: named("started", "name")},
	audit.ActionProcessStopped:        {kind: sites, tell: named("stopped", "name")},
	audit.ActionProcessRestarted:      {kind: sites, tell: named("restarted", "name")},
	audit.ActionProcessRun:            {kind: sites, tell: named("ran", "name")},
	audit.ActionProcessBuild:          {kind: sites, tell: func(d details) said { return said{what: "had " + d["name"] + " built anew"} }},
	audit.ActionEnvironmentSet:        {kind: sites, many: setVariables, tell: named("set the variable", "name")},
	audit.ActionEnvironmentRemoved:    {kind: sites, tell: named("removed the variable", "name")},
	audit.ActionContainerAppCreated:   {kind: sites, tell: named("added the app", "name")},
	audit.ActionContainerAppUpdated:   {kind: sites, tell: named("changed the app", "name")},
	audit.ActionContainerAppRemoved:   {kind: sites, tell: named("removed the app", "name")},
	audit.ActionContainerAppStarted:   {kind: sites, tell: named("started", "name")},
	audit.ActionContainerAppStopped:   {kind: sites, tell: named("stopped", "name")},
	audit.ActionContainerAppRestarted: {kind: sites, tell: named("restarted", "name")},
	audit.ActionContainerImages:       {kind: sites, tell: named("got new versions for the app", "name")},
	audit.ActionRegistryLoginSet:      {kind: sites, tell: named("entered a login for", "registry")},
	audit.ActionRegistryLoginRemoved:  {kind: sites, tell: named("removed the login for", "registry")},
	audit.ActionBackupStarted:         {kind: sites, tell: plain("made a backup")},
	audit.ActionBackupNightlyChanged:  {kind: sites, tell: nightly},
	audit.ActionBackupRestored: {kind: sites, tell: func(d details) said {
		return said{what: "brought something back from a backup", more: sentence(d["what"])}
	}},
	audit.ActionProjectRestored:  {kind: sites, tell: plain("brought this project back from a backup")},
	audit.ActionBackupDownloaded: {kind: sites, tell: func(d details) said { return said{what: "downloaded a backup", more: sentence(d["what"])} }},
	audit.ActionZoneCreated:      {kind: sites, tell: named("turned on DNS for", "name")},
	audit.ActionZoneChanged:      {kind: sites, tell: named("changed the DNS of", "name")},
	audit.ActionZoneRemoved:      {kind: sites, tell: named("turned off DNS for", "name")},
	audit.ActionZoneSigned:       {kind: sites, tell: named("signed the DNS of", "name")},
	audit.ActionZoneUnsigned:     {kind: sites, tell: named("no longer signed the DNS of", "name")},
	audit.ActionMoveStarted:      {kind: sites, tell: plain("began to bring everything here from another server")},
	audit.ActionMoveLive:         {kind: sites, tell: plain("had what came from another server go live here")},
	audit.ActionMoveGivenUp:      {kind: sites, tell: plain("gave up bringing what is on another server")},
	audit.ActionArchiveBrought:   {kind: sites, tell: plain("brought a file with a site from elsewhere")},
	audit.ActionDomainRenewAsked: {kind: sites, owners: true, tell: func(d details) said { return said{what: "asked for " + d["domain"] + " to be renewed"} }},
	audit.ActionDomainCode:       {kind: sites, owners: true, tell: func(d details) said { return said{what: "read the code with which " + d["domain"] + " can move away"} }},
	audit.ActionDomainUnlocked:   {kind: sites, owners: true, tell: func(d details) said { return said{what: "unlocked " + d["domain"] + ", so that it can move away"} }},
	audit.ActionDomainLocked:     {kind: sites, owners: true, tell: named("locked", "domain")},
	audit.ActionDomainHolder:     {kind: sites, owners: true, tell: named("changed the holder of", "domain")},

	audit.ActionMailDomainAdded:     {kind: email, tell: named("turned on email for", "domain")},
	audit.ActionMailDomainChanged:   {kind: email, tell: named("changed the email settings of", "domain")},
	audit.ActionMailDomainRemoved:   {kind: email, tell: named("turned off email for", "domain")},
	audit.ActionMailboxCreated:      {kind: email, many: addedBoxes, tell: aboutBox("added the mailbox %s")},
	audit.ActionMailboxChanged:      {kind: email, tell: aboutBox("changed the mailbox %s")},
	audit.ActionMailboxRemoved:      {kind: email, tell: aboutBox("removed the mailbox %s")},
	audit.ActionMailboxOpened:       {kind: email, tell: aboutBox("opened the mailbox %s")},
	audit.ActionMailPasswordAdded:   {kind: email, tell: aboutBox("made a password for %s")},
	audit.ActionMailPasswordRemoved: {kind: email, tell: aboutBox("removed a password of %s")},
	audit.ActionMailAddressSaved: {kind: email, tell: func(d details) said {
		s := aboutBox("changed where mail to %s goes")(d)
		s.more = "To " + d["to"]
		return s
	}},
	audit.ActionMailAddressRemoved: {kind: email, tell: aboutBox("removed the address %s")},
	audit.ActionMailFetchStarted: {kind: email, tell: func(d details) said {
		s := aboutBox("began to bring the mail of %s here")(d)
		s.more = "From " + d["from"]
		return s
	}},
	audit.ActionMailFetchEnded: {kind: email, tell: aboutBox("stopped bringing the mail of %s here")},
	audit.ActionSenderLetGo:    {kind: email, tell: func(d details) said { return said{what: "let " + d["sender"] + " send mail again"} }},

	audit.ActionFileWritten:       {kind: files, many: changedFiles, tell: aboutFile("changed")},
	audit.ActionFileUploaded:      {kind: files, many: changedFiles, tell: aboutFile("uploaded")},
	audit.ActionDirectoryMade:     {kind: files, many: changedFiles, tell: aboutFile("made the folder")},
	audit.ActionFileRenamed:       {kind: files, many: changedFiles, tell: aboutFile("renamed")},
	audit.ActionFileDeleted:       {kind: files, many: changedFiles, tell: aboutFile("deleted")},
	audit.ActionFileModeChanged:   {kind: files, many: changedFiles, tell: aboutFile("changed who may read")},
	audit.ActionFileSetAside:      {kind: files, tell: aboutFile("set aside")},
	audit.ActionFilePutBack:       {kind: files, tell: aboutFile("put back")},
	audit.ActionFileOriginalBack:  {kind: files, tell: aboutFile("brought back the original of")},
	audit.ActionFileAccepted:      {kind: files, tell: aboutFile("said that it is all right to have")},
	audit.ActionFileUnaccepted:    {kind: files, tell: aboutFile("had its server look again at")},
	audit.ActionTerminalOpened:    {kind: files, tell: plain("opened a terminal")},
	audit.ActionSSHKeyAdded:       {kind: files, tell: named("added the SSH key", "name")},
	audit.ActionSSHKeyRemoved:     {kind: files, tell: named("removed the SSH key", "name")},
	audit.ActionFTPAccountCreated: {kind: files, tell: named("added the FTP account", "login")},
	audit.ActionFTPAccountChanged: {kind: files, tell: named("changed the FTP account", "login")},
	audit.ActionFTPPasswordSet:    {kind: files, tell: func(d details) said { return said{what: "gave the FTP account " + d["login"] + " a new password"} }},
	audit.ActionFTPAccountRemoved: {kind: files, tell: named("removed the FTP account", "login")},

	audit.ActionLookBegan: {kind: people, owners: true, tell: func(d details) said {
		return said{what: "looked at your panel", more: "“" + d["reason"] + "”. Whoever looks can change nothing"}
	}},
	audit.ActionPersonInvited: {kind: people, owners: true, tell: func(d details) said {
		return said{what: "invited " + d["email"], more: may(d["role"])}
	}},
	audit.ActionInvitationRevoked: {kind: people, owners: true, tell: named("took back the invitation of", "email")},
	audit.ActionInvitationAccepted: {kind: people, owners: true, tell: func(d details) said {
		return said{what: "accepted the invitation", more: may(d["role"])}
	}},
	audit.ActionPersonRoleChanged: {kind: people, owners: true, tell: func(d details) said {
		return said{what: "changed what " + d["person"] + " may do", more: may(d["role"])}
	}},
	audit.ActionPersonRemoved:   {kind: people, owners: true, tell: func(d details) said { return said{what: "removed " + d["person"], more: "They can no longer get in"} }},
	audit.ActionPersonLeft:      {kind: people, owners: true, tell: plain("left")},
	audit.ActionPersonByProgram: {kind: people, owners: true, tell: named("let in", "email")},
	audit.ActionCustomerRenamed: {kind: people, owners: true, tell: func(d details) said {
		return said{what: "changed your name here to " + d["name"], more: "It was " + d["was"]}
	}},
	audit.ActionEmailRecoverySet: {kind: people, owners: true, tell: func(d details) said {
		if d["on"] == "true" {
			return said{what: "turned on getting back in by email", more: "Whoever has lost their passkey gets a link"}
		}
		return said{what: "turned off getting back in by email"}
	}},
	audit.ActionProgramCreated: {kind: people, owners: true, tell: named("let in the program", "name")},
	audit.ActionProgramChanged: {kind: people, owners: true, tell: named("changed what may be done by the program", "name")},
	audit.ActionProgramStopped: {kind: people, owners: true, tell: named("stopped the program", "name")},
	audit.ActionProgramGoesOn:  {kind: people, owners: true, tell: func(d details) said { return said{what: "let the program " + d["name"] + " work again"} }},
	audit.ActionProgramRemoved: {kind: people, owners: true, tell: named("removed the program", "name")},
}

// sentence begins a text with a capital letter.
func sentence(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func madeProject(d details) said {
	s := said{what: "made this project"}
	if d["plan"] != "" {
		s.more = "Its plan is " + d["plan"]
	}
	return s
}

// changedLimits tells what a project may use now. More room is what most ask for.
func changedLimits(d details) said {
	s := said{what: "changed what this project may use"}
	was, _ := strconv.ParseUint(d["old_disk_bytes"], 10, 64)
	is, err := strconv.ParseUint(d["disk_bytes"], 10, 64)
	unlimited := d["disk_bytes"] == "none" && was > 0
	if more := err == nil && was > 0 && is > was; more || unlimited {
		s.what = "gave you more room"
	}
	var parts []string
	if d["plan"] != "" {
		parts = append(parts, "Its plan is "+d["plan"])
	}
	if err == nil && is > 0 {
		parts = append(parts, fmt.Sprintf("%.4g GB of space", float64(is)/(1<<30)))
	}
	s.more = strings.Join(parts, ", with ")
	if d["plan"] == "" {
		s.more = sentence(s.more)
	}
	return s
}

func addedSite(d details) said {
	if of := d["copy_of"]; of != "" {
		return said{what: "made a copy of " + of, more: d["name"]}
	}
	s := said{what: "added the site " + d["name"]}
	// Such as "wordpress, revision 3".
	if app, _, _ := strings.Cut(d["catalog"], ","); app != "" {
		s.more = "With " + readable(app)
	}
	return s
}

// things says how many changes came from a copy.
func things(n string) string {
	if n == "1" {
		return "One thing"
	}
	return n + " things"
}

func nightly(d details) said {
	switch d["nightly"] {
	case "false", "off", "no":
		return said{what: "turned off the copy of each night"}
	}
	return said{what: "turned on the copy of each night"}
}

// updatedWordPress names what was updated, if it is little.
func updatedWordPress(d details) said {
	var names []string
	if d["core"] != "" {
		names = append(names, "WordPress")
	}
	more := 0
	extensions := 0
	for _, list := range []string{d["plugins"], d["themes"]} {
		for _, n := range strings.Split(list, ", ") {
			if left, ok := strings.CutPrefix(n, "and "); ok {
				k, _ := strconv.Atoi(strings.TrimSuffix(left, " more"))
				more += k
			} else if n != "" {
				names = append(names, readable(n))
				extensions++
			}
		}
	}
	at := " in " + d["name"]
	all := len(names) + more
	switch {
	case all == 0:
		return said{what: "updated the translations" + at, brief: "updated the translations"}
	case all == 1:
		return said{what: "updated " + names[0] + at, brief: "updated " + names[0]}
	case all <= 3:
		return said{what: "updated " + strings.Join(names[:all-1], ", ") + " and " + names[all-1] + at, brief: briefly(d, all)}
	}
	return said{what: fmt.Sprintf("updated %d things%s", all, at), brief: briefly(d, all), more: strings.Join(names[:min(len(names), 6)], ", ") + andMore(all-min(len(names), 6))}
}

func andMore(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(" and %d more", n)
}

// briefly says how much of WordPress was updated.
func briefly(d details, all int) string {
	if d["core"] == "" && d["themes"] == "" {
		return fmt.Sprintf("updated %d plugins", all)
	}
	return fmt.Sprintf("updated %d things", all)
}

// readable makes words of the name by which WordPress knows a plugin: "contact-form-7" is "Contact form 7".
func readable(slug string) string {
	if name := known[slug]; name != "" {
		return name
	}
	return sentence(strings.ReplaceAll(slug, "-", " "))
}

// known are names that are written otherwise than one would guess.
var known = map[string]string{
	"wordpress": "WordPress", "woocommerce": "WooCommerce", "wordpress-seo": "Yoast SEO", "contact-form-7": "Contact Form 7", "wpforms-lite": "WPForms",
	"litespeed-cache": "LiteSpeed Cache", "seo-by-rank-math": "Rank Math SEO", "google-site-kit": "Site Kit by Google", "wp-mail-smtp": "WP Mail SMTP",
	"nextcloud": "Nextcloud", "phpbb": "phpBB",
}

func aboutBox(words string) func(details) said {
	return func(d details) said {
		address := d["address"]
		s := said{what: fmt.Sprintf(words, address)}
		if box, _, ok := strings.Cut(address, "@"); ok {
			s.brief = fmt.Sprintf(words, box+"@")
		}
		return s
	}
}

// aboutFile tells of one file by its name, and where it is.
func aboutFile(verb string) func(details) said {
	return func(d details) said {
		p := d.of("path", "to")
		if p == "" {
			return said{}
		}
		s := said{what: verb + " " + path.Base(p), paths: []string{p}}
		if from := d["from"]; from != "" && path.Dir(from) != path.Dir(p) {
			s.what = "moved " + path.Base(p)
		} else if from != "" {
			s.what = verb + " " + path.Base(from) + " to " + path.Base(p)
		}
		if dir := path.Dir(p); dir != "." && dir != "/" {
			s.more = "In " + strings.TrimPrefix(dir, "/")
		}
		return s
	}
}

// may says in words what a role lets somebody do.
func may(role string) string {
	switch role {
	case "owner":
		return "They may do everything, and see the bills"
	case "member":
		return "They may change everything in the projects"
	case "read_only":
		return "They may look, and change nothing"
	}
	return ""
}
