// SPDX-License-Identifier: AGPL-3.0-only

// Package mailreport reads the reports that other providers send about a domain's mail
// (ADR-0038, decision 18): who sent in its name (DMARC, RFC 7489), and whether they
// could bring mail with encryption (TLS, RFC 8460). ik-mail reads and keeps them, and
// the agent sums them up when somebody asks.
package mailreport

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Name is what is before the @ of the address in each domain to which reports go.
const Name = "mail-reports"

const (
	// maxText is how long a report may be once it is unpacked.
	maxText = 16 << 20
	// maxRows and maxFailures are how much is kept of one, and maxWord how much of a
	// word in it.
	maxRows     = 300
	maxFailures = 20
	maxWord     = 200
	// maxParts and maxDeep bound how far a message is taken apart.
	maxParts, maxDeep = 20, 4
	// maxSpan is for how long a report may be.
	maxSpan = 32 * 24 * time.Hour
)

// Report is what is kept of one.
type Report struct {
	// Domain is what it is about, and From the domain that sent it, as the message
	// proved.
	Domain string    `json:"domain"`
	From   string    `json:"from"`
	ID     string    `json:"id"`
	Begin  time.Time `json:"begin"`
	End    time.Time `json:"end"`
	// Rows are those of a DMARC report.
	Rows []Row `json:"rows,omitempty"`
	// Connections and Failed are those of a TLS report, with the reasons.
	Connections uint64   `json:"connections,omitempty"`
	Failed      uint64   `json:"failed,omitempty"`
	Failures    []string `json:"failures,omitempty"`
}

// Row is what a server sent in the domain's name.
type Row struct {
	Address netip.Addr `json:"address"`
	// Messages is how many, Passed how many of them were proved to be from the domain,
	// and Refused how many were not delivered to an inbox for that.
	Messages uint64 `json:"messages"`
	Passed   uint64 `json:"passed,omitempty"`
	Refused  uint64 `json:"refused,omitempty"`
}

var errNone = errors.New("there is no report in it")

// Read finds the report in a message.
func Read(message io.Reader) (*Report, error) {
	m, err := mail.ReadMessage(message)
	if err != nil {
		return nil, err
	}
	parts := 0
	r, err := find(m.Header.Get("Content-Type"), m.Header.Get("Content-Transfer-Encoding"), m.Body, 0, &parts)
	if err == nil && r == nil {
		err = errNone
	}
	return r, err
}

// find looks for a report in a part of a message.
func find(kind, encoding string, body io.Reader, deep int, parts *int) (*Report, error) {
	if *parts++; *parts > maxParts || deep > maxDeep {
		return nil, errNone
	}
	media, params, err := mime.ParseMediaType(kind)
	if err != nil {
		media = strings.ToLower(strings.TrimSpace(strings.SplitN(kind, ";", 2)[0]))
	}
	if strings.HasPrefix(media, "multipart/") {
		mr := multipart.NewReader(body, params["boundary"])
		for {
			// The raw one, as the other takes quoted-printable apart by itself.
			p, err := mr.NextRawPart()
			if errors.Is(err, io.EOF) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			r, err := find(p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding"), p, deep+1, parts)
			if r != nil || err != nil {
				return r, err
			}
		}
	}
	if strings.HasPrefix(media, "text/plain") || strings.HasPrefix(media, "text/html") || media == "" {
		return nil, nil // what is written to people
	}
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	}
	text, err := readAll(body)
	if err != nil {
		return nil, err
	}
	if text, err = unpack(text); err != nil || text == nil {
		return nil, err
	}
	switch text = bytes.TrimSpace(bytes.TrimPrefix(text, []byte("\ufeff"))); {
	case bytes.HasPrefix(text, []byte("<")):
		return readDMARC(text)
	case bytes.HasPrefix(text, []byte("{")):
		return readTLS(text)
	}
	return nil, nil
}

func readAll(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxText+1))
	if err == nil && len(b) > maxText {
		err = errors.New("it is too long")
	}
	return b, err
}

// unpack takes what is packed with gzip or in a ZIP file out of it. What it is, the
// first bytes say, as providers name it in many ways.
func unpack(b []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(b, []byte("\x1f\x8b")):
		z, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		return readAll(z)
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File[:min(len(z.File), maxParts)] {
			if n := strings.ToLower(f.Name); !strings.HasSuffix(n, ".xml") && !strings.HasSuffix(n, ".json") {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			text, err := readAll(r)
			_ = r.Close()
			return text, err
		}
		return nil, nil
	}
	return b, nil
}

// word makes something of a report fit to be kept and shown.
func word(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(strings.TrimSpace(s), "?"))
	if len(s) > maxWord {
		s = strings.ToValidUTF8(s[:maxWord], "") + "…"
	}
	return s
}

func domain(s string) string { return strings.TrimSuffix(strings.ToLower(word(s)), ".") }

type dmarc struct {
	XMLName  xml.Name `xml:"feedback"`
	Metadata struct {
		ID    string `xml:"report_id"`
		Range struct {
			Begin int64 `xml:"begin"`
			End   int64 `xml:"end"`
		} `xml:"date_range"`
	} `xml:"report_metadata"`
	Policy struct {
		Domain string `xml:"domain"`
	} `xml:"policy_published"`
	Records []struct {
		Row struct {
			Address string `xml:"source_ip"`
			Count   uint64 `xml:"count"`
			Result  struct {
				Disposition string `xml:"disposition"`
				DKIM        string `xml:"dkim"`
				SPF         string `xml:"spf"`
			} `xml:"policy_evaluated"`
		} `xml:"row"`
	} `xml:"record"`
}

func readDMARC(text []byte) (*Report, error) {
	d := xml.NewDecoder(bytes.NewReader(text))
	// Some say that they are written in other letters; all that is read here is the
	// same in them.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var f dmarc
	if err := d.Decode(&f); err != nil {
		return nil, fmt.Errorf("a DMARC report: %w", err)
	}
	r := &Report{Domain: domain(f.Policy.Domain), ID: word(f.Metadata.ID), Begin: time.Unix(f.Metadata.Range.Begin, 0).UTC(), End: time.Unix(f.Metadata.Range.End, 0).UTC()}
	pass := func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "pass") }
	for _, one := range f.Records {
		a, err := netip.ParseAddr(strings.TrimSpace(one.Row.Address))
		if err != nil || one.Row.Count == 0 || one.Row.Count > 1<<40 {
			continue
		}
		row := Row{Address: a.Unmap().WithZone(""), Messages: one.Row.Count}
		if pass(one.Row.Result.DKIM) || pass(one.Row.Result.SPF) {
			row.Passed = row.Messages
		}
		if how := strings.ToLower(strings.TrimSpace(one.Row.Result.Disposition)); how == "reject" || how == "quarantine" {
			row.Refused = row.Messages
		}
		r.Rows = append(r.Rows, row)
	}
	r.Rows = sum(r.Rows, maxRows)
	return r, r.check()
}

// sum puts the rows of the same address together, those with the most messages first.
func sum(rows []Row, most int) []Row {
	at := map[netip.Addr]int{}
	var out []Row
	for _, r := range rows {
		i, ok := at[r.Address]
		if !ok {
			i = len(out)
			at[r.Address] = i
			out = append(out, Row{Address: r.Address})
		}
		out[i].Messages += r.Messages
		out[i].Passed += r.Passed
		out[i].Refused += r.Refused
	}
	slices.SortStableFunc(out, func(a, b Row) int {
		if a.Messages != b.Messages {
			return map[bool]int{true: -1, false: 1}[a.Messages > b.Messages]
		}
		return a.Address.Compare(b.Address)
	})
	return out[:min(len(out), most)]
}

type tlsReport struct {
	ID    string `json:"report-id"`
	Range struct {
		Begin time.Time `json:"start-datetime"`
		End   time.Time `json:"end-datetime"`
	} `json:"date-range"`
	Policies []struct {
		Policy struct {
			Domain string `json:"policy-domain"`
		} `json:"policy"`
		Summary struct {
			Good uint64 `json:"total-successful-session-count"`
			Bad  uint64 `json:"total-failure-session-count"`
		} `json:"summary"`
		Failures []struct {
			Result string `json:"result-type"`
			Host   string `json:"receiving-mx-hostname"`
			Code   string `json:"failure-reason-code"`
		} `json:"failure-details"`
	} `json:"policies"`
}

func readTLS(text []byte) (*Report, error) {
	var t tlsReport
	if err := json.Unmarshal(text, &t); err != nil {
		return nil, fmt.Errorf("a TLS report: %w", err)
	}
	r := &Report{ID: word(t.ID), Begin: t.Range.Begin.UTC(), End: t.Range.End.UTC()}
	for _, p := range t.Policies {
		d := domain(p.Policy.Domain)
		if r.Domain == "" {
			r.Domain = d
		}
		if d != r.Domain || p.Summary.Good > 1<<40 || p.Summary.Bad > 1<<40 {
			continue
		}
		r.Connections += p.Summary.Good + p.Summary.Bad
		r.Failed += p.Summary.Bad
		for _, f := range p.Failures {
			why := word(f.Result)
			if f.Host != "" {
				why += " at " + domain(f.Host)
			}
			if f.Code != "" {
				why += ": " + word(f.Code)
			}
			if why != "" && !slices.Contains(r.Failures, why) && len(r.Failures) < maxFailures {
				r.Failures = append(r.Failures, why)
			}
		}
	}
	return r, r.check()
}

func (r *Report) check() error {
	switch {
	case r.Domain == "":
		return errors.New("a report about no domain")
	case r.Begin.Year() < 2020 || r.End.Before(r.Begin) || r.End.Sub(r.Begin) > maxSpan:
		return errors.New("a report about no time that can be")
	}
	return nil
}
