// SPDX-License-Identifier: AGPL-3.0-only

// Package tried has words for what came of updates of WordPress that were tried on a copy (ADR-0088).
package tried

import (
	"cmp"
	"fmt"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// What the agent says of an update.
const (
	Good    = "good"
	IsWorse = "worse"
	Failed  = "failed"
)

// Of reads what the agent said, as the database has it; what cannot be read is nothing.
func Of(raw []byte) *agentv1.WordPressTried {
	out := &agentv1.WordPressTried{}
	if len(raw) > 0 && (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(raw, out) != nil {
		return &agentv1.WordPressTried{}
	}
	return out
}

// Held are the updates that made something worse.
func Held(t *agentv1.WordPressTried) (out []*agentv1.WordPressTriedUpdate) {
	for _, u := range t.GetUpdates() {
		if u.GetState() == IsWorse {
			out = append(out, u)
		}
	}
	return out
}

// Worse says in a few words what was worse with an update: "the page Checkout answers with the error 500".
func Worse(u *agentv1.WordPressTriedUpdate) string {
	var out []string
	for i, w := range u.GetWorse() {
		if i == 2 {
			out = append(out, fmt.Sprintf("%d more pages are worse", len(u.GetWorse())-i))
			break
		}
		if len(w.GetFaults()) > 0 {
			out = append(out, "the page "+cmp.Or(w.GetTitle(), w.GetPath())+" "+faultText(w.GetFaults()[0]))
		}
	}
	return strings.Join(out, ", and ")
}

// faultText goes on after "the page Checkout".
func faultText(f *agentv1.WordPressFault) string {
	names := strings.Join(f.GetNames(), ", ")
	switch f.GetWhat() {
	case "fails":
		if f.GetIs() > 0 {
			return fmt.Sprintf("answers with the error %d", f.GetIs())
		}
		return "does not work: " + cmp.Or(names, "it did not answer")
	case "leads":
		return "leads to " + names
	case "says":
		return "shows an error of PHP"
	case "raw":
		return "shows [" + names + "] in place of what belongs there"
	case "fields":
		return "lacks something that one can fill in or press: " + names
	case "pays":
		return "no longer offers to pay with " + names
	case "parts":
		if names == "" {
			return "has no style any more"
		}
		return "lacks styles or scripts"
	case "words":
		return fmt.Sprintf("has lost %d of its %d lines", f.GetWas()-min(f.GetIs(), f.GetWas()), f.GetWas())
	case "title":
		return "has no title any more"
	}
	return "is worse"
}
