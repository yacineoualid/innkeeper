// SPDX-License-Identifier: AGPL-3.0-only

package filter

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// arg is a field that somebody sent.
type arg struct{ name, value string }

// fields takes a body apart, or as much of it as there is, into its fields and the names of
// uploaded files. What is in the files is not looked at: no rule could tell much, and it is
// most of what people send.
func fields(contentType string, body []byte) (out []arg, files []string) {
	kind, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		kind = strings.ToLower(strings.TrimSpace(contentType))
	}
	switch {
	case len(body) == 0:
	case kind == "" || kind == "application/x-www-form-urlencoded":
		out = form(string(body))
	case kind == "multipart/form-data":
		out, files = parts(body, params["boundary"])
	case kind == "application/json" || strings.HasSuffix(kind, "+json"):
		out = fromJSON(body)
	case kind == "application/xml" || kind == "text/xml" || strings.HasSuffix(kind, "+xml"):
		out = fromXML(body)
	case strings.HasPrefix(kind, "text/") || kind == "application/graphql":
		if text := string(body); utf8.ValidString(text[:max(0, len(text)-utf8.UTFMax)]) {
			// Some programs send forms and JSON as text.
			if t := bytes.TrimSpace(body); len(t) > 0 && (t[0] == '{' || t[0] == '[') {
				return fromJSON(body), nil
			}
			out = []arg{{"body", text}}
		}
	}
	return out, files
}

func form(s string) []arg {
	var out []arg
	for part := range strings.SplitSeq(s, "&") {
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		out = append(out, arg{plain(name), plain(value)})
	}
	return out
}

// plain decodes a part of a form. What cannot be decoded stays.
func plain(s string) string {
	if d, err := url.QueryUnescape(s); err == nil {
		return d
	}
	return strings.ReplaceAll(s, "+", " ")
}

func parts(body []byte, boundary string) (out []arg, files []string) {
	if boundary == "" {
		return []arg{{"body", string(body)}}, nil
	}
	r := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		p, err := r.NextRawPart()
		if err != nil {
			return out, files
		}
		if n := p.FileName(); n != "" {
			files = append(files, n)
			continue
		}
		b, _ := io.ReadAll(p) // cut off, it has what there is
		out = append(out, arg{p.FormName(), string(b)})
	}
}

// fromJSON names fields as Coraza does: json.a.0.b.
func fromJSON(body []byte) []arg {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	type level struct {
		name  string
		list  bool
		n     int
		key   string
		value bool // an object's next token is a value
	}
	stack := []level{{name: "json", value: true}}
	var out []arg
	for {
		t, err := d.Token()
		if err != nil {
			// What was cut off, or is no JSON at all, is looked at as it is.
			if rest := body[min(int(d.InputOffset()), len(body)):]; err != io.EOF && len(bytes.TrimSpace(rest)) > 0 { //nolint:errorlint // Token returns it as it is
				out = append(out, arg{stack[len(stack)-1].name, string(rest)})
			}
			return out
		}
		top := &stack[len(stack)-1]
		at := top.name
		if len(stack) > 1 {
			if top.list {
				at += "." + strconv.Itoa(top.n)
			} else {
				at += "." + top.key
			}
		}
		if delim, ok := t.(json.Delim); ok {
			switch delim {
			case '{', '[':
				if len(stack) > 64 {
					return append(out, arg{at, string(body[min(int(d.InputOffset()), len(body)):])})
				}
				if top.list {
					top.n++
				}
				top.value = false
				stack = append(stack, level{name: at, list: delim == '['})
			default:
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if len(stack) > 1 && !top.list && !top.value {
			top.key, _ = t.(string)
			top.value = true
			continue
		}
		if top.list {
			top.n++
		}
		top.value = false
		switch v := t.(type) {
		case string:
			out = append(out, arg{at, v})
		case json.Number:
			out = append(out, arg{at, v.String()})
		}
	}
}

func fromXML(body []byte) []arg {
	d := xml.NewDecoder(bytes.NewReader(body))
	d.Strict = false
	var out []arg
	at := "xml"
	for {
		t, err := d.RawToken()
		if err != nil {
			if rest := body[min(int(d.InputOffset()), len(body)):]; len(bytes.TrimSpace(rest)) > 0 {
				out = append(out, arg{at, string(rest)})
			}
			return out
		}
		switch v := t.(type) {
		case xml.StartElement:
			at = "xml." + v.Name.Local
			for _, a := range v.Attr {
				out = append(out, arg{at + "." + a.Name.Local, a.Value})
			}
		case xml.CharData:
			if s := strings.TrimSpace(string(v)); s != "" {
				out = append(out, arg{at, s})
			}
		case xml.Directive:
			// Such as an entity that reads a file.
			out = append(out, arg{"xml", "<!" + string(v) + ">"})
		}
	}
}
