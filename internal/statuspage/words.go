// SPDX-License-Identifier: AGPL-3.0-only

package statuspage

import (
	"slices"
	"strconv"
	"strings"
)

// both is a text in the two languages of the page.
type both struct{ EN, DE string }

func (b both) in(language string) string {
	if language == "de" {
		return b.DE
	}
	return b.EN
}

// PartNames are what the parts are called.
var partNames = map[Part]both{
	Sites:     {"Websites", "Websites"},
	Email:     {"Email", "E-Mail"},
	Databases: {"Databases", "Datenbanken"},
	Panel:     {"The panel", "Das Panel"},
	DNS:       {"Name servers", "Nameserver"},
}

// PartName is what a part is called in a language.
func PartName(p Part, language string) string { return partNames[p].in(language) }

var stateNames = map[State]both{
	Works:    {"Works", "Läuft"},
	WorkedOn: {"Being worked on", "Wird gewartet"},
	Trouble:  {"Has trouble", "Gestört"},
	Away:     {"Away", "Ausgefallen"},
}

var overall = map[State]both{
	Works:    {"Everything works", "Alles läuft"},
	WorkedOn: {"We are working on it", "Wir arbeiten daran"},
	Trouble:  {"Something does not work as it should", "Etwas läuft nicht, wie es soll"},
	Away:     {"Something does not work", "Etwas ist ausgefallen"},
}

var texts = map[string]both{
	"title":     {"Status", "Status"},
	"else":      {"All else works.", "Alles andere läuft."},
	"looked":    {"We look each minute, last at", "Wir sehen jede Minute nach, zuletzt um"},
	"ago":       {"90 days ago", "Vor 90 Tagen"},
	"today":     {"Today", "Heute"},
	"now":       {"What goes on now", "Was gerade los ist"},
	"soon":      {"Planned work", "Geplante Arbeiten"},
	"lately":    {"The last 90 days", "Die letzten 90 Tage"},
	"nothing":   {"Nothing was wrong.", "Es gab keine Störung."},
	"work":      {"Work", "Arbeiten"},
	"since":     {"since", "seit"},
	"from":      {"from", "von"},
	"until":     {"until", "bis"},
	"common":    {"For all", "Für alle"},
	"all":       {"All servers", "Alle Server"},
	"state":     {"How things are", "Der Stand"},
	"silent":    {"We have heard nothing from the server for a while", "Seit einiger Zeit hören wir nichts vom Server"},
	"silentwhy": {"So nobody knows whether what stands below is still true. We last heard from it on", "Deshalb weiß niemand, ob das Folgende noch stimmt. Zuletzt hörten wir von ihm am"},
	"watched":   {"Whoever looks after the server gets an alarm when that happens.", "Wer sich um den Server kümmert, bekommt dann einen Alarm."},
	"wrote":     {"Whoever looks after the server wrote on", "Wer sich um den Server kümmert, schrieb am"},
	"unasked":   {"What stands here is what we know ourselves. If something does not work and is not here, tell us.", "Hier steht, was wir selbst wissen. Geht etwas nicht, das hier fehlt, sagen Sie es uns."},
	"panel":     {"To the panel", "Zum Panel"},
	"feed":      {"As a feed (Atom)", "Als Feed (Atom)"},
	"noscript":  {"This page looks again each minute if your browser may run its script.", "Diese Seite schaut jede Minute neu nach, wenn Ihr Browser ihr Skript ausführen darf."},
	"times":     {"Times are those of your computer.", "Zeiten sind die Ihres Computers."},
}

// several are the parts whose names are of many.
var several = []Part{Sites, Databases, DNS}

// onOne is how a part is that alone is not as it should be, in the sentence for all.
func onOne(p Part, s State) both {
	name, has, is, ist := partNames[p], "has", "is", "ist"
	if slices.Contains(several, p) {
		has, is, ist = "have", "are", "sind"
	}
	switch s {
	case Away:
		return both{name.EN + " " + is + " away", name.DE + " " + ist + " ausgefallen"}
	case Trouble:
		return both{name.EN + " " + has + " trouble", name.DE + " " + ist + " gestört"}
	}
	return both{"We are working on it: " + lower(name.EN), "Wir arbeiten daran: " + name.DE}
}

// lower is for a name that stands within a sentence.
func lower(s string) string { return strings.ToLower(s[:1]) + s[1:] }

// lately says what the bars of some days show.
func lately(known, bad int) both {
	days, tage := "the last "+strconv.Itoa(known)+" days", "den letzten "+strconv.Itoa(known)+" Tagen"
	if known == 1 {
		days, tage = "the last day", "den letzten 24 Stunden"
	}
	switch bad {
	case 0:
		return both{"In " + days + ", nothing was wrong.", "In " + tage + " gab es keine Störung."}
	case 1:
		return both{"In " + days + ", something was wrong on one day.", "In " + tage + " gab es an einem Tag eine Störung."}
	}
	return both{"In " + days + ", something was wrong on " + strconv.Itoa(bad) + " days.", "In " + tage + " gab es an " + strconv.Itoa(bad) + " Tagen eine Störung."}
}
