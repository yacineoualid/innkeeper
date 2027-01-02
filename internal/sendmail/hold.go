// SPDX-License-Identifier: AGPL-3.0-only

package sendmail

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A copy of a site sends no mail (ADR-0087, decision 6). What its programs give
// to sendmail is kept in a folder beside the copy, where the panel finds it.
const (
	// CopyFolder stands beside the document root of a copy, and CopyAbout in it
	// says of what it is one. Both are the agent's. Without them, a site is none.
	CopyFolder = ".innkeeper-copy"
	CopyAbout  = "about.json"
	// CopyMail has the mails: as JSON from WordPress, and from here as they are.
	CopyMail = "mail"
	// CopyVariable is set for the programs that a copy starts.
	CopyVariable = "INNKEEPER_COPY"
	// HeldFor is the header that says to whom a held mail would have gone.
	HeldFor = "X-Innkeeper-Held-For"
)

const (
	// maxHeld is how many mails are kept, and maxHeldSize how much of each.
	maxHeld     = 200
	maxHeldSize = 1 << 20
)

// CopyOf returns the mark of the copy for which this program sends, or "": of
// that which the environment names, or else of that in whose folder it runs.
// PHP starts it in the folder of the page.
func CopyOf(variable, folder string) string {
	is := func(dir string) bool {
		fi, err := os.Stat(filepath.Join(dir, CopyAbout))
		return err == nil && fi.Mode().IsRegular()
	}
	if filepath.IsAbs(variable) && filepath.Base(variable) == CopyFolder && is(variable) {
		return variable
	}
	if !filepath.IsAbs(folder) {
		return ""
	}
	for dir := filepath.Clean(folder); ; dir = filepath.Dir(dir) {
		if mark := filepath.Join(dir, CopyFolder); is(mark) {
			return mark
		}
		if dir == filepath.Dir(dir) {
			return ""
		}
	}
}

// Hold keeps a message in the mark of a copy, in place of sending it.
func Hold(mark string, m Message, now time.Time) error {
	dir := filepath.Join(mark, CopyMail)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Error{Later, "this is a copy of a site, and its mail cannot be kept: " + err.Error()}
	}
	raw := make([]byte, 6)
	_, _ = rand.Read(raw) // never fails
	name := filepath.Join(dir, fmt.Sprintf("%010d-%s", now.Unix(), hex.EncodeToString(raw)))
	to := strings.NewReplacer("\r", "", "\n", "").Replace(strings.Join(m.To[:min(len(m.To), 50)], ", "))
	body := slices.Concat([]byte(HeldFor+": "+to+"\r\n"), m.Body[:min(len(m.Body), maxHeldSize)])
	err := os.WriteFile(name+".new", body, 0o600)
	if err == nil {
		err = os.Rename(name+".new", name+".eml")
	}
	if err != nil {
		_ = os.Remove(name + ".new")
		return Error{Later, "this is a copy of a site, and its mail cannot be kept: " + err.Error()}
	}
	var all []string
	for _, kind := range []string{"*.eml", "*.json"} {
		found, _ := filepath.Glob(filepath.Join(dir, kind))
		all = append(all, found...)
	}
	slices.Sort(all) // by their time
	for _, old := range all[:max(len(all)-maxHeld, 0)] {
		_ = os.Remove(old)
	}
	return nil
}
