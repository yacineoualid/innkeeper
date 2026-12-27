// SPDX-License-Identifier: AGPL-3.0-only

package opensrs

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// OpenSRS talks in lists of keys and values, written as XML. In Go, such a value is a string,
// an assoc or an array.
type (
	assoc map[string]any
	array []any
)

const (
	head = "<?xml version='1.0' encoding='UTF-8' standalone='no' ?>\n<!DOCTYPE OPS_envelope SYSTEM 'ops.dtd'>\n"
	// deepest is how far values are inside of others at most.
	deepest = 20
)

var errEnvelope = errors.New("this is no answer of OpenSRS")

// Encode writes an envelope. The same values are always the same bytes, as they are signed.
func encode(a assoc) []byte {
	var b bytes.Buffer
	b.WriteString(head)
	b.WriteString("<OPS_envelope><header><version>0.9</version></header><body><data_block>")
	write(&b, a)
	b.WriteString("</data_block></body></OPS_envelope>")
	return b.Bytes()
}

func write(b *bytes.Buffer, v any) {
	item := func(key string, v any) {
		b.WriteString(`<item key="`)
		_ = xml.EscapeText(b, []byte(key)) // a buffer takes all
		b.WriteString(`">`)
		write(b, v)
		b.WriteString("</item>")
	}
	switch v := v.(type) {
	case assoc:
		b.WriteString("<dt_assoc>")
		for _, key := range slices.Sorted(maps.Keys(v)) {
			item(key, v[key])
		}
		b.WriteString("</dt_assoc>")
	case array:
		b.WriteString("<dt_array>")
		for i, one := range v {
			item(strconv.Itoa(i), one)
		}
		b.WriteString("</dt_array>")
	case string:
		_ = xml.EscapeText(b, []byte(v))
	default:
		panic(fmt.Sprintf("OpenSRS has no %T", v))
	}
}

// decode reads an envelope.
func decode(r io.Reader) (assoc, error) {
	d := xml.NewDecoder(r)
	for {
		t, err := d.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errEnvelope, err)
		}
		if s, ok := t.(xml.StartElement); ok && s.Name.Local == "data_block" {
			break
		}
	}
	v, err := read(d, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errEnvelope, err)
	}
	a, ok := v.(assoc)
	if !ok {
		return nil, errEnvelope
	}
	return a, nil
}

// read reads what is in an element up to its end: other elements, or words.
func read(d *xml.Decoder, depth int) (any, error) {
	if depth > deepest {
		return nil, errors.New("it goes too deep")
	}
	var words strings.Builder
	var out any
	for {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := t.(type) {
		case xml.CharData:
			words.Write(t)
		case xml.EndElement:
			if out == nil {
				out = strings.TrimSpace(words.String())
			}
			return out, nil
		case xml.StartElement:
			switch t.Name.Local {
			case "dt_assoc", "dt_array":
				if out, err = items(d, t.Name.Local == "dt_array", depth); err != nil {
					return nil, err
				}
			case "dt_scalar", "dt_scalarref":
				if out, err = read(d, depth+1); err != nil {
					return nil, err
				}
			default:
				return nil, fmt.Errorf("%.40q is not known", t.Name.Local)
			}
		}
	}
}

func items(d *xml.Decoder, list bool, depth int) (any, error) {
	type one struct {
		n int
		v any
	}
	var all []one
	a := assoc{}
	for {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := t.(type) {
		case xml.EndElement:
			if !list {
				return a, nil
			}
			// Their keys are the order, and need not be in it.
			slices.SortStableFunc(all, func(x, y one) int { return x.n - y.n })
			out := make(array, len(all))
			for i, x := range all {
				out[i] = x.v
			}
			return out, nil
		case xml.StartElement:
			if t.Name.Local != "item" {
				return nil, fmt.Errorf("%.40q is not known", t.Name.Local)
			}
			key := ""
			for _, x := range t.Attr {
				if x.Name.Local == "key" {
					key = x.Value
				}
			}
			v, err := read(d, depth+1)
			if err != nil {
				return nil, err
			}
			if !list {
				a[key] = v
				continue
			}
			n, err := strconv.Atoi(key)
			if err != nil {
				return nil, fmt.Errorf("%.20q is no place in a list", key)
			}
			all = append(all, one{n, v})
		}
	}
}

// text returns what is at a key, or nothing.
func (a assoc) text(key string) string { s, _ := a[key].(string); return s }

// in returns the values at a key, or none.
func (a assoc) in(key string) assoc { v, _ := a[key].(assoc); return v }

// list returns the list at a key. An empty one can be written as words.
func (a assoc) list(key string) array { v, _ := a[key].(array); return v }

// yes says whether a flag is on.
func (a assoc) yes(key string) bool { s := a.text(key); return s == "1" || s == "Y" }
