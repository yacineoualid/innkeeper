// SPDX-License-Identifier: AGPL-3.0-only

package openapi

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Gone compares two documents, and says what programs may count on in the first and do not find in the
// second (decision 8): calls, fields, values, and that a call needs no more than it did. What is new
// is no matter.
func Gone(before, after []byte) ([]string, error) {
	var b, a Document
	if err := json.Unmarshal(before, &b); err != nil {
		return nil, fmt.Errorf("the document from before: %w", err)
	}
	if err := json.Unmarshal(after, &a); err != nil {
		return nil, fmt.Errorf("the document: %w", err)
	}
	c := &comparer{before: b.Components.Schemas, after: a.Components.Schemas, done: map[string]bool{}}
	for path, verbs := range b.Paths {
		for verb, was := range verbs {
			at := strings.ToUpper(verb) + " " + path
			is := a.Paths[path][verb]
			if is == nil {
				c.gone = append(c.gone, at+" is gone")
				continue
			}
			c.operation(at, was, is)
		}
	}
	slices.Sort(c.gone)
	return slices.Compact(c.gone), nil
}

type comparer struct {
	before, after map[string]*Schema
	done          map[string]bool
	gone          []string
}

var levels = []string{"see", "see and change", "all"}

func (c *comparer) operation(at string, was, is *Operation) {
	if was.Needs.Area != is.Needs.Area || slices.Index(levels, is.Needs.Level) > slices.Index(levels, was.Needs.Level) {
		c.gone = append(c.gone, fmt.Sprintf("%s needs %s for %s now, and not %s for %s", at, is.Needs.Level, is.Needs.Area, was.Needs.Level, was.Needs.Area))
	}
	for _, f := range was.Needs.For {
		if !slices.Contains(is.Needs.For, f) {
			c.gone = append(c.gone, fmt.Sprintf("%s is not for programs of a %s any more", at, f))
		}
	}
	for _, p := range was.Parameters {
		i := slices.IndexFunc(is.Parameters, func(q Parameter) bool { return q.Name == p.Name && q.In == p.In })
		if i < 0 {
			c.gone = append(c.gone, fmt.Sprintf("%s has no %s in its %s any more", at, p.Name, p.In))
			continue
		}
		c.schema(at+", "+p.Name, p.Schema, is.Parameters[i].Schema)
	}
	c.schema(at+", the body", content(was.RequestBody), content(is.RequestBody))
	answer := func(o *Operation) *Schema { m, _ := o.Responses["200"].(map[string]any); return content(m) }
	c.schema(at+", the answer", answer(was), answer(is))
}

// content is the schema of a body, as it comes out of JSON.
func content(m map[string]any) *Schema {
	if m == nil {
		return nil
	}
	var v struct {
		Content map[string]struct{ Schema *Schema }
	}
	b, err := json.Marshal(m)
	if err != nil || json.Unmarshal(b, &v) != nil {
		return nil
	}
	return v.Content["application/json"].Schema
}

func (c *comparer) schema(at string, was, is *Schema) {
	if was == nil {
		return
	}
	if is == nil {
		c.gone = append(c.gone, at+" is gone")
		return
	}
	if was.Ref != is.Ref || was.Type != is.Type || was.Format != is.Format || was.ContentEncoding != is.ContentEncoding {
		c.gone = append(c.gone, at+" is something else")
		return
	}
	if was.Ref != "" {
		name := was.Ref[strings.LastIndexByte(was.Ref, '/')+1:]
		if !c.done[name] {
			c.done[name] = true
			c.schema(name, c.before[name], c.after[name])
		}
		return
	}
	for _, v := range was.Enum {
		if !slices.Contains(is.Enum, v) {
			c.gone = append(c.gone, at+" has no "+v+" any more")
		}
	}
	for name, p := range was.Properties {
		c.schema(at+"."+name, p, is.Properties[name])
	}
	c.schema(at+", each", was.Items, is.Items)
	c.schema(at+", each", was.Additional, is.Additional)
}
