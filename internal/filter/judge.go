// SPDX-License-Identifier: AGPL-3.0-only

// Package filter is ik-filter (ADR-0040, decisions 7 to 15): it looks at the requests that
// the edge shows it, by the rules of the OWASP Core Rule Set, and keeps a list of what
// looked like an attack.
//
// The rules only say what they find. What that means is decided here: a finding counts as
// much as the rules' makers say, and an attack is what reaches five.
package filter

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	coreruleset "github.com/corazawaf/coraza-coreruleset/v4"
	"github.com/corazawaf/coraza/v3"
	"github.com/corazawaf/coraza/v3/types"
	"github.com/corazawaf/coraza/v3/types/variables"

	"github.com/yacineoualid/innkeeper/internal/attackfilter"
)

//go:embed wordpress.conf
var wordPress string

const (
	// enough is the score at which a request counts as an attack: that of one certain sign.
	enough = 5
	// Headers that were harmless are not looked at again for a while: they are the same for
	// each picture of a page, and most of the work.
	headsKept = 10 * time.Minute
	maxHeads  = 20_000
)

// setup is in place of the rules' own examples. Requests that apps need are allowed:
// more methods, and all types of content.
const setup = `
SecRuleEngine DetectionOnly
SecRequestBodyAccess On
SecResponseBodyAccess Off
SecAuditEngine Off
SecAction "id:900000,phase:1,pass,t:none,nolog,setvar:tx.blocking_paranoia_level=1,setvar:tx.detection_paranoia_level=1"
SecAction "id:900200,phase:1,pass,t:none,nolog,setvar:'tx.allowed_methods=GET HEAD POST OPTIONS PUT PATCH DELETE PROPFIND PROPPATCH MKCOL COPY MOVE LOCK UNLOCK REPORT SEARCH PURGE'"
SecAction "id:900240,phase:1,pass,t:none,nolog,setvar:'tx.restricted_extensions=.bak/ .backup/ .bk/ .bkp/ .old/ .sql/ .sqlite/ .sqlite3/ .log/ .ini/ .inc/ .conf/ .pem/ .key/ .pfx/ .jks/ .mdb/ .swp/ .tfstate/ .rdb/'"
SecAction "id:900250,phase:1,pass,t:none,nolog,setvar:'tx.restricted_headers_basic=/proxy/ /x-middleware-subrequest/'"
SecAction "id:900990,phase:1,pass,t:none,nolog,setvar:tx.crs_setup_version=4250"
`

// Rules that do not fit how the edge shows a request.
const without = `
# The type of the content and its charset: apps have many.
SecRuleRemoveById 920420 920480 920530
# How long the body is, and how it came: the edge knows, and the body here is its beginning.
SecRuleRemoveById 920160 920170 920171 920180 920181 920340
# An address in place of a name: the edge knows no such site.
SecRuleRemoveById 920350
`

// Finding is what a rule says of a request.
type Finding struct {
	Rule int `json:"rule"`
	// Where is the part of the request: "field q", "cookie x", "header Referer" or "address".
	Where string `json:"where"`

	score int
}

// Judge looks at requests.
type Judge struct {
	now   func() time.Time
	build func(wordPress bool) (coraza.WAF, error)

	mu    sync.Mutex
	rules map[bool]coraza.WAF
	heads map[[32]byte]head
}

// head is what was found in a request's headers.
type head struct {
	found []Finding
	until time.Time
}

// NewJudge returns a Judge. The rules are read with the first request that needs them.
func NewJudge() *Judge {
	return &Judge{now: time.Now, build: newRules, rules: map[bool]coraza.WAF{}, heads: map[[32]byte]head{}}
}

func newRules(isWordPress bool) (coraza.WAF, error) {
	text := setup + "Include @owasp_crs/REQUEST-901-INITIALIZATION.conf\n"
	if isWordPress {
		text += wordPress + "\n"
	}
	// Those that look for attacks. What an answer has is not looked at, and the scores are
	// added up here.
	for _, f := range []string{
		"905-COMMON-EXCEPTIONS", "911-METHOD-ENFORCEMENT", "913-SCANNER-DETECTION", "920-PROTOCOL-ENFORCEMENT", "921-PROTOCOL-ATTACK",
		"930-APPLICATION-ATTACK-LFI", "931-APPLICATION-ATTACK-RFI", "932-APPLICATION-ATTACK-RCE", "933-APPLICATION-ATTACK-PHP",
		"934-APPLICATION-ATTACK-GENERIC", "941-APPLICATION-ATTACK-XSS", "942-APPLICATION-ATTACK-SQLI",
		"943-APPLICATION-ATTACK-SESSION-FIXATION", "944-APPLICATION-ATTACK-JAVA",
	} {
		text += "Include @owasp_crs/REQUEST-" + f + ".conf\n"
	}
	return coraza.NewWAF(coraza.NewWAFConfig().WithRootFS(coreruleset.FS).WithDirectives(text + without))
}

func (j *Judge) waf(isWordPress bool) (coraza.WAF, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if w := j.rules[isWordPress]; w != nil {
		return w, nil
	}
	w, err := j.build(isWordPress)
	if err != nil {
		return nil, fmt.Errorf("read the rules: %w", err)
	}
	j.rules[isWordPress] = w
	return w, nil
}

// Look returns what looks like an attack in a request; nothing if it does not. What the
// site makes an exception of does not count.
func (j *Judge) Look(q *attackfilter.Question) ([]Finding, error) {
	w, err := j.waf(q.WordPress)
	if err != nil {
		return nil, err
	}
	p := cleanPath(q.URI)
	var found []Finding
	for _, f := range append(slices.Clone(j.head(w, q)), j.rest(w, q)...) {
		if !slices.Contains(q.Exceptions, attackfilter.Exception{Rule: f.Rule, Path: p}) {
			found = append(found, f)
		}
	}
	sum := 0
	for _, f := range found {
		sum += f.score
	}
	if sum < enough {
		return nil, nil
	}
	slices.SortStableFunc(found, func(a, b Finding) int { return cmp.Compare(b.score, a.score) })
	return found, nil
}

func cleanPath(uri string) string {
	raw, _, _ := strings.Cut(uri, "?")
	if p, err := url.PathUnescape(raw); err == nil {
		raw = p
	}
	return path.Clean("/" + raw)
}

// about are the headers that say what the request is. They are looked at with it.
var about = []string{"Host", "Content-Type", "Content-Length", "Content-Encoding", "Transfer-Encoding", "Range", "Expect", "Accept"}

// head looks at all other headers, unless it knows them.
func (j *Judge) head(w coraza.WAF, q *attackfilter.Question) []Finding {
	sum := sha256.New()
	fmt.Fprint(sum, q.WordPress)
	lines := make([]attackfilter.Line, 0, len(q.Head))
	for _, l := range q.Head {
		if l.Name = http.CanonicalHeaderKey(l.Name); slices.Contains(about, l.Name) {
			continue
		}
		lines = append(lines, l)
		var n [8]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(l.Name)))   //nolint:gosec // a header
		binary.BigEndian.PutUint32(n[4:], uint32(len(l.Value))) //nolint:gosec // as above
		sum.Write(n[:])
		sum.Write([]byte(l.Name + l.Value))
	}
	var key [32]byte
	sum.Sum(key[:0])
	now := j.now()
	j.mu.Lock()
	h, known := j.heads[key]
	j.mu.Unlock()
	if known && now.Before(h.until) {
		return h.found
	}
	tx := w.NewTransaction()
	defer func() { _ = tx.Close() }()
	start(tx, q, "/", http.MethodGet)
	tx.AddRequestHeader("Accept", "*/*")
	for _, l := range lines {
		tx.AddRequestHeader(l.Name, l.Value)
	}
	tx.ProcessRequestHeaders()
	_, _ = tx.ProcessRequestBody()
	h = head{found: findings(tx), until: now.Add(headsKept)}
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.heads) >= maxHeads {
		clear(j.heads)
	}
	j.heads[key] = h
	return h.found
}

// rest looks at the address, at what says how to read the body, and at the body.
func (j *Judge) rest(w coraza.WAF, q *attackfilter.Question) []Finding {
	tx := w.NewTransaction()
	defer func() { _ = tx.Close() }()
	start(tx, q, q.URI, q.Method)
	accept, kind := "*/*", ""
	for _, l := range q.Head {
		switch name := http.CanonicalHeaderKey(l.Name); {
		case name == "Accept":
			accept = l.Value
		case name == "Content-Type":
			kind = l.Value
			tx.AddRequestHeader(name, l.Value)
		case name != "Host" && name != "Content-Length" && slices.Contains(about, name):
			tx.AddRequestHeader(name, l.Value)
		}
	}
	tx.AddRequestHeader("Accept", accept)
	tx.AddRequestHeader("User-Agent", "Mozilla/5.0")
	if q.Length > 0 {
		tx.AddRequestHeader("Content-Length", strconv.FormatInt(q.Length, 10))
	}
	args, files := fields(kind, q.Body)
	for _, a := range args {
		tx.AddPostRequestArgument(a.name, a.value)
	}
	for _, f := range files {
		tx.AddRequestHeader("X-Filename", f) // where the rules look for one as well
	}
	tx.ProcessRequestHeaders()
	_, _ = tx.ProcessRequestBody()
	return findings(tx)
}

func start(tx types.Transaction, q *attackfilter.Question, uri, method string) {
	from, _ := netip.ParseAddr(q.From)
	tx.ProcessConnection(from.String(), 0, "127.0.0.1", 443)
	tx.ProcessURI(uri, method, q.Proto)
	tx.AddRequestHeader("Host", q.Host)
	tx.SetServerName(q.Host)
}

// scores are how much a rule's finding counts, as the rules' makers have it.
var scores = map[types.RuleSeverity]int{
	types.RuleSeverityEmergency: 5, types.RuleSeverityAlert: 5, types.RuleSeverityCritical: 5, types.RuleSeverityError: 4, types.RuleSeverityWarning: 3, types.RuleSeverityNotice: 2,
}

// usual is what looks like an attack to a rule, and is what programs say each day.
var usual = []Finding{
	// GraphQL's $first and $in are names, where MongoDB has them for conditions.
	{Rule: 942290, Where: "field json.query"},
}

func findings(tx types.Transaction) []Finding {
	var out []Finding
	for _, m := range tx.MatchedRules() {
		id := m.Rule().ID()
		score := scores[m.Rule().Severity()]
		if id < 911000 || id >= 949000 || score == 0 || m.Message() == "" {
			continue
		}
		f := Finding{Rule: id, Where: "request", score: score}
		if d := m.MatchedDatas(); len(d) > 0 {
			f.Where = where(d[0].Variable(), d[0].Key())
			// A rule that goes through all headers says last which one it means.
			if last := d[len(d)-1]; strings.HasPrefix(last.Key(), "header_name_") {
				f.Where = where(variables.RequestHeaders, http.CanonicalHeaderKey(strings.Trim(last.Value(), "/")))
			}
		}
		if !slices.Contains(usual, Finding{Rule: id, Where: f.Where}) {
			out = append(out, f)
		}
	}
	return out
}

// where says which part of a request a rule means, without what was in it.
func where(v variables.RuleVariable, key string) string {
	if len(key) > 60 {
		key = key[:60] + "…"
	}
	key = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(key, "?"))
	switch v {
	case variables.Args, variables.ArgsGet, variables.ArgsPost, variables.ArgsNames, variables.ArgsGetNames, variables.ArgsPostNames:
		return "field " + key
	case variables.RequestCookies, variables.RequestCookiesNames:
		return "cookie " + key
	case variables.RequestHeaders, variables.RequestHeadersNames:
		if strings.EqualFold(key, "X-Filename") {
			return "name of a file"
		}
		return "header " + key
	}
	return "address"
}
