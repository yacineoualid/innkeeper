// SPDX-License-Identifier: AGPL-3.0-only

package suspend

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const maxReason = 1000

// ReasonFrom reads why projects are suspended, or somebody is stopped, for these people to read.
func ReasonFrom(s string) (string, error) { return reasonFrom(s) }

// reasonFrom reads why a project is suspended, which its people read.
func reasonFrom(s string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	switch {
	case s == "":
		return "", connect.NewError(connect.CodeInvalidArgument, "say why the project is suspended: its people read it")
	case utf8.RuneCountInString(s) > maxReason:
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("the reason has more than %d characters", maxReason))
	case !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }):
		return "", connect.NewError(connect.CodeInvalidArgument, "the reason has characters that cannot be shown")
	}
	return s, nil
}

// maxBasis and maxBecause bound which law or clause it is, and why it applies.
const maxBasis, maxBecause = 300, 2000

var (
	grounds = map[hostingv1.SuspensionGround]Ground{
		hostingv1.SuspensionGround_SUSPENSION_GROUND_BROKEN_INTO: BrokenInto, hostingv1.SuspensionGround_SUSPENSION_GROUND_LAW: Law,
		hostingv1.SuspensionGround_SUSPENSION_GROUND_TERMS: Terms, hostingv1.SuspensionGround_SUSPENSION_GROUND_OTHER: Other,
	}
	founds = map[hostingv1.SuspensionFound]Found{
		hostingv1.SuspensionFound_SUSPENSION_FOUND_REPORTED: Reported, hostingv1.SuspensionFound_SUSPENSION_FOUND_LOOKED: Looked,
		hostingv1.SuspensionFound_SUSPENSION_FOUND_PROGRAM: Program,
	}
)

// WhyFrom reads why a project is suspended, and what the law wants to be told about it.
func WhyFrom(reason string, g *hostingv1.SuspensionGrounds) (Why, error) {
	text, err := reasonFrom(reason)
	if err != nil {
		return Why{}, err
	}
	bad := func(what string) (Why, error) {
		return Why{}, connect.NewError(connect.CodeInvalidArgument, what)
	}
	w := Why{Text: text, Ground: grounds[g.GetGround()], Found: founds[g.GetFound()], ForGood: g.GetForGood()}
	if w.Ground == "" {
		w.Ground = Other
	}
	if !w.Owed() {
		return w, nil
	}
	if w.Basis = strings.Join(strings.Fields(g.GetBasis()), " "); w.Basis == "" || utf8.RuneCountInString(w.Basis) > maxBasis || strings.ContainsFunc(w.Basis, unicode.IsControl) {
		return bad(fmt.Sprintf("say in at most %d characters which law or which clause of your terms it is", maxBasis))
	}
	if w.Because = strings.TrimSpace(strings.ReplaceAll(g.GetBecause(), "\r\n", "\n")); w.Because == "" || utf8.RuneCountInString(w.Because) > maxBecause ||
		strings.ContainsFunc(w.Because, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return bad(fmt.Sprintf("say in at most %d characters why that applies", maxBecause))
	}
	if w.Found == "" {
		return bad("say how you came to know of it")
	}
	return w, nil
}

// GroundsOf are what kind of reason the staff gave; nil for one that is not theirs.
func GroundsOf(r db.Suspension) *hostingv1.SuspensionGrounds {
	if r.Ground == "" {
		return nil
	}
	out := &hostingv1.SuspensionGrounds{Basis: r.Basis, Because: r.Because, ForGood: r.ForGood}
	for k, g := range grounds {
		if string(g) == r.Ground {
			out.Ground = k
		}
	}
	for k, f := range founds {
		if string(f) == r.Found {
			out.Found = k
		}
	}
	return out
}
