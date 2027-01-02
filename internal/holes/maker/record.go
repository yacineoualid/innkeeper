// SPDX-License-Identifier: AGPL-3.0-only

package maker

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
)

// record is what we read of an entry of the CVE list, in its format 5.
type record struct {
	Meta struct {
		ID        string `json:"cveId"`
		State     string `json:"state"`
		By        string `json:"assignerShortName"`
		Published string `json:"datePublished"`
	} `json:"cveMetadata"`
	Containers struct {
		CNA container   `json:"cna"`
		ADP []container `json:"adp"`
	} `json:"containers"`
}

type container struct {
	Affected     []affected                     `json:"affected"`
	Descriptions []struct{ Lang, Value string } `json:"descriptions"`
	References   []struct {
		URL string `json:"url"`
	} `json:"references"`
	Problems []struct {
		Descriptions []struct {
			CWE  string `json:"cweId"`
			Text string `json:"description"`
		} `json:"descriptions"`
	} `json:"problemTypes"`
	Metrics []struct {
		V40   *points `json:"cvssV4_0"`
		V31   *points `json:"cvssV3_1"`
		V30   *points `json:"cvssV3_0"`
		Other *struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		} `json:"other"`
	} `json:"metrics"`
}

type affected struct {
	Vendor     string          `json:"vendor"`
	Product    string          `json:"product"`
	Package    string          `json:"packageName"`
	Collection string          `json:"collectionURL"`
	Versions   []affectedRange `json:"versions"`
	Default    string          `json:"defaultStatus"`
}

type affectedRange struct {
	Version  string `json:"version"`
	Status   string `json:"status"`
	LessThan string `json:"lessThan"`
	UpTo     string `json:"lessThanOrEqual"`
	Changes  []struct {
		At     string `json:"at"`
		Status string `json:"status"`
	} `json:"changes"`
}

type points struct {
	Score  float64 `json:"baseScore"`
	Vector string  `json:"vectorString"`
}

func (r *record) text() string {
	var b strings.Builder
	for _, d := range r.Containers.CNA.Descriptions {
		if strings.HasPrefix(strings.ToLower(d.Lang), "en") {
			b.WriteString(d.Value)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (r *record) published() time.Time {
	t, err := time.Parse(time.RFC3339, r.Meta.Published)
	if err != nil {
		// Some leave out where the clock is.
		t, _ = time.Parse("2006-01-02T15:04:05.999", r.Meta.Published)
	}
	return t
}

// points returns the newest kind of points that somebody gave: those who entered the hole, or others after them.
func (r *record) points() *points {
	for _, c := range append([]container{r.Containers.CNA}, r.Containers.ADP...) {
		for _, m := range c.Metrics {
			if p := cmp.Or(m.V31, m.V30, m.V40); p != nil {
				return p
			}
		}
	}
	return nil
}

// used reports whether somebody breaks into sites by it, as the US agency CISA notes for each entry.
func (r *record) used() bool {
	for _, c := range r.Containers.ADP {
		for _, m := range c.Metrics {
			if m.Other == nil {
				continue
			}
			if m.Other.Type == "kev" {
				return true
			}
			var content struct {
				Options []map[string]string `json:"options"`
			}
			if m.Other.Type != "ssvc" || json.Unmarshal(m.Other.Content, &content) != nil {
				continue
			}
			if slices.ContainsFunc(content.Options, func(o map[string]string) bool { return strings.EqualFold(o["Exploitation"], "active") }) {
				return true
			}
		}
	}
	return false
}

var (
	someAccount = regexp.MustCompile(`(?i)\b(subscriber|customer|student|any authenticated user|low[- ]privileged user)`)
	writing     = regexp.MustCompile(`(?i)\b(contributor|author|editor|custom)([- ]level)?\b`)
	nobody      = regexp.MustCompile(`(?i)\bunauthenticated\b`)
	running     = regexp.MustCompile(`(?i)\b(administrator|admin|shop manager|shop_manager)([- ]level)?\b`)
	needs       = regexp.MustCompile(`PR:([NLH])`)
	click       = regexp.MustCompile(`UI:([NRPA])`)
)

// who reads who can use it, from the points, and which account it takes, from the words.
func (r *record) who() (who holes.Who, clicks bool) {
	text := r.text()
	vector := ""
	if p := r.points(); p != nil {
		vector = p.Vector
	}
	need := ""
	if m := needs.FindStringSubmatch(vector); m != nil {
		need = m[1]
	}
	if m := click.FindStringSubmatch(vector); m != nil {
		clicks = m[1] != "N"
	}
	byAccount := someAccount.MatchString(text)
	switch {
	case need == "N" && byAccount && !nobody.MatchString(text):
		// Their points say that nobody needs an account, and their words that one does.
		return holes.Account, clicks
	case need == "N":
		return holes.Anyone, clicks
	case need == "L" && byAccount:
		return holes.Account, clicks
	case need == "L" && writing.MatchString(text):
		return holes.Writer, clicks
	case need == "L":
		return holes.Login, clicks
	case need == "H":
		return holes.Admin, clicks
	}
	// Without points, the words alone.
	switch {
	case nobody.MatchString(text):
		who = holes.Anyone
	case byAccount:
		who = holes.Account
	case writing.MatchString(text):
		who = holes.Writer
	case running.MatchString(text):
		who = holes.Admin
	}
	what := r.what()
	return who, clicks || what == holes.Tricks || who == holes.Anyone && what == holes.Scripts && !strings.Contains(strings.ToLower(text), "stored")
}

// byNumber is what the kinds of holes of the CWE list let somebody do.
var byNumber = map[string]holes.What{}

func init() {
	for what, all := range map[holes.What]string{
		holes.Runs:     "77 78 94 95 96 97 98 434 502 829 913 1321 1336",
		holes.Takes:    "250 255 259 266 267 268 269 270 287 288 289 290 294 302 304 305 306 307 330 338 340 345 384 521 522 592 620 640 798 1390",
		holes.Database: "89 90 564 943",
		holes.Files:    "22 23 24 25 26 27 29 35 36 61 73 552 610 611",
		holes.Scripts:  "74 79 80 83 87 116 150 1021",
		holes.Rights:   "20 284 285 425 639 645 693 732 749 841 862 863 915",
		holes.Sees:     "200 201 203 204 209 215 219 256 311 312 359 497 530 532 538 540 548 922 1230",
		holes.Tricks:   "352",
		holes.Calls:    "918",
		holes.Leads:    "601",
	} {
		for _, n := range strings.Fields(all) {
			byNumber["CWE-"+n] = what
		}
	}
}

// byWords is for entries without a number, the surest first.
var byWords = []struct {
	words *regexp.Regexp
	what  holes.What
}{
	{regexp.MustCompile(`(?i)sql injection`), holes.Database},
	{regexp.MustCompile(`(?i)remote code execution|arbitrary code|arbitrary (php )?function|object injection|(local|remote|php) file inclusion|(arbitrary|unrestricted|malicious) file upload|upload arbitrary files|webshell|backdoor`), holes.Runs},
	{regexp.MustCompile(`(?i)privilege escalation|escalation of privilege|authentication bypass|account takeover|create (an )?administrator|reset the password`), holes.Takes},
	{regexp.MustCompile(`(?i)cross[- ]site request forgery|\bCSRF\b`), holes.Tricks},
	{regexp.MustCompile(`(?i)cross[- ]site scripting|\bXSS\b|html injection`), holes.Scripts},
	{regexp.MustCompile(`(?i)directory traversal|path traversal|arbitrary file (read|download|deletion|delete)|delete arbitrary files|read arbitrary files`), holes.Files},
	{regexp.MustCompile(`(?i)server[- ]side request forgery|\bSSRF\b`), holes.Calls},
	{regexp.MustCompile(`(?i)open redirect`), holes.Leads},
	{regexp.MustCompile(`(?i)(information|data) (exposure|disclosure|leak)|sensitive (information|data)`), holes.Sees},
	{regexp.MustCompile(`(?i)missing authori[sz]ation|missing capability|broken access control|insecure direct object|unauthori[sz]ed`), holes.Rights},
}

func (r *record) what() holes.What {
	for _, p := range r.Containers.CNA.Problems {
		for _, d := range p.Descriptions {
			if w := byNumber[d.CWE]; w != "" {
				return w
			}
		}
	}
	text := r.text()
	for _, p := range r.Containers.CNA.Problems {
		for _, d := range p.Descriptions {
			text += d.Text + "\n"
		}
	}
	for _, w := range byWords {
		if w.words.MatchString(text) {
			return w.what
		}
	}
	return ""
}

var (
	// written are the versions as the makers of code on GitHub write them, such as ">= 4.1.33, < 5.8.3".
	written = regexp.MustCompile(`^(<=|>=|<|>|=)?\s*v?([0-9][0-9A-Za-z._+-]{0,39})$`)
	good    = regexp.MustCompile(`^[0-9][0-9A-Za-z._+-]{0,39}$`)
	prior   = regexp.MustCompile(`^versions? prior to v?([0-9][0-9.]{0,20})$`)
)

// ranges are the versions that have the hole; none if they cannot be read.
func (a affected) ranges() []holes.Range {
	var out []holes.Range
	// Who says that all are affected names those that are not.
	if a.Default == "affected" && !slices.ContainsFunc(a.Versions, func(v affectedRange) bool { return v.Status == "affected" }) {
		fixed := ""
		for _, v := range a.Versions {
			if at := clean(v.Version); v.Status == "unaffected" && v.LessThan == "" && at != "" && (fixed == "" || holes.Compare(at, fixed) < 0) {
				fixed = at
			}
		}
		if fixed != "" {
			return []holes.Range{{Fixed: fixed}}
		}
		return nil
	}
	for _, v := range a.Versions {
		if v.Status != "affected" {
			continue
		}
		r := holes.Range{From: clean(v.Version), To: clean(v.UpTo), Fixed: clean(v.LessThan)}
		for _, c := range v.Changes {
			if at := clean(c.At); c.Status == "unaffected" && at != "" && r.Fixed == "" {
				r.Fixed = at
			}
		}
		switch {
		case (v.UpTo != "" && r.To == "") || (v.LessThan != "" && r.Fixed == ""):
			// An end that cannot be read is none: better no word than one for all versions.
			continue
		case r.To == "" && r.Fixed == "":
			out = append(out, fromWords(v.Version)...)
			continue
		case r.From != "" && r.Fixed != "" && holes.Compare(r.From, r.Fixed) >= 0, r.From != "" && r.To != "" && holes.Compare(r.From, r.To) >= 0:
			// Older entries of WPScan's say "1.3.8.5, before 1.3.8.5", and mean all before it.
			r.From = ""
		}
		if r.Fixed != "" && r.To != "" && holes.Compare(r.To, r.Fixed) < 0 {
			// With both there are versions in between, of which nobody says anything. The fix counts.
			r.To = ""
		}
		out = append(out, r)
	}
	return out
}

// fromWords reads a version that stands alone, or a range in signs.
func fromWords(s string) []holes.Range {
	s = strings.TrimSpace(s)
	if m := prior.FindStringSubmatch(s); m != nil {
		return []holes.Range{{Fixed: m[1]}}
	}
	var r holes.Range
	for _, p := range strings.Split(s, ",") {
		m := written.FindStringSubmatch(strings.TrimSpace(p))
		if m == nil || clean(m[2]) == "" {
			return nil
		}
		switch m[1] {
		case "<":
			r.Fixed = m[2]
		case "<=":
			r.To = m[2]
		case ">=", ">":
			r.From = m[2]
		default:
			r.From, r.To = m[2], m[2]
		}
	}
	if r.To == "" && r.Fixed == "" {
		return nil // all from there on: nobody can have meant that for years
	}
	return []holes.Range{r}
}

// clean returns a version, or "" for what means none.
func clean(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	if !good.MatchString(s) || strings.Trim(s, "0.") == "" {
		return ""
	}
	return s
}
