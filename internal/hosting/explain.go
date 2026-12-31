// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/store"
)

const (
	// explainLines is how much of a log is searched for the last error, and explainWait how long the server may take.
	explainLines = 300
	explainWait  = 5 * time.Second
	// maxSays is how long an error may be.
	maxSays = 600
)

// ExplainSite says what is known of why a site does not work.
func (h siteHandler) ExplainSite(ctx context.Context, req *hostingv1.ExplainSiteRequest) (*hostingv1.ExplainSiteResponse, error) {
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	st, err := h.s.store.Queries().TroubleOfSite(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoSite
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read what is wrong with a site", err)
	}
	out := &hostingv1.ExplainSiteResponse{Problem: st.Problem}
	if st.Problem == "" || st.CheckedAt == nil {
		return out, nil
	}
	since := *st.CheckedAt
	if st.BeganAt != nil {
		since = *st.BeganAt
	}
	out.Since = timestamppb.New(since)
	if st.Kind != site.KindPHP {
		return out, nil
	}
	resp, err := h.s.nodes.Ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadSiteLog{
		ReadSiteLog: &agentv1.ReadSiteLogRequest{Account: st.AccountName, Site: st.Name, Log: agentv1.SiteLog_SITE_LOG_ERROR, Lines: explainLines},
	}}, explainWait)
	if err != nil || resp.GetReadSiteLog() == nil {
		// What is known without the server is worth an answer.
		h.s.log.WarnContext(ctx, "could not read the log of a site that does not work", "site", id, "error", err)
		return out, nil
	}
	if e, ok := lastError(resp.GetReadSiteLog().GetLines(), st.AccountName, since); ok {
		out.Says, out.File, out.Line = e.says, e.file, e.line
	}
	return out, nil
}

// phpError is an error of PHP that ends a page, as Apache writes it into a site's log.
var phpError = regexp.MustCompile(`PHP (Parse error|Fatal error|Compile Error|Recoverable fatal error|Core error):\s+(.+?) in (/[^:'"]+?)(?::(\d+)| on line (\d+))`)

// logTime is when Apache wrote a line, in the server's own time zone, which the line does not say.
var logTime = regexp.MustCompile(`^\[(\w{3} \w{3} +\d{1,2} \d{2}:\d{2}:\d{2})(?:\.\d+)? (\d{4})\]`)

type siteError struct {
	says string
	file string
	line uint32
}

// lastError finds the last error of PHP in a log. One that must be older than the trouble is none of it.
func lastError(lines []string, account string, since time.Time) (siteError, bool) {
	home := "/home/" + account + "/"
	for i := len(lines) - 1; i >= 0; i-- {
		found := phpError.FindAllStringSubmatch(lines[i], -1)
		if len(found) == 0 {
			continue
		}
		if m := logTime.FindStringSubmatch(lines[i]); m != nil {
			// Somewhere on earth it is up to 12 hours earlier than in UTC.
			if at, err := time.Parse("Mon Jan _2 15:04:05 2006", m[1]+" "+m[2]); err == nil && at.Add(12*time.Hour).Before(since.Add(-10*time.Minute)) {
				return siteError{}, false
			}
		}
		m := found[len(found)-1]
		n, _ := strconv.ParseUint(m[4]+m[5], 10, 32)
		e := siteError{line: uint32(n)} //nolint:gosec // parsed as 32 bits
		where := m[3]
		if rest, ok := strings.CutPrefix(where, home); ok && !strings.Contains(rest, "..") {
			e.file, where = rest, rest
		}
		what, _, _ := strings.Cut(m[2], `\n`)
		e.says = oneLine("PHP " + m[1] + ": " + what + " in " + where + " on line " + strconv.FormatUint(n, 10))
		return e, true
	}
	return siteError{}, false
}

// oneLine makes a program's words fit into a line.
func oneLine(s string) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(r rune) bool { return !unicode.IsPrint(r) || r == ' ' }), " ")
	if r := []rune(s); len(r) > maxSays {
		s = string(r[:maxSays]) + "…"
	}
	return s
}
