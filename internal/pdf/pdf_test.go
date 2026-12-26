// SPDX-License-Identifier: AGPL-3.0-only

package pdf_test

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/pdf"
)

func sample() *pdf.Doc {
	d := pdf.New(pdf.Info{Title: "Bill 1 <&>", Author: "Ada Hosting", Subject: "A test", Language: "en", Producer: "Innkeeper", Made: time.Date(2027, 1, 4, 12, 0, 0, 5, time.UTC)})
	p := d.Page()
	p.Text(50, 60, pdf.Bold, 18, pdf.Gray(0), "Grüße aus Łódź, Αθήνα и Київ")
	p.Text(50, 90, pdf.Regular, 10, pdf.Color{R: 0.5}, "€ 12.50 – “quoted” {braces} 漢")
	p.TextRight(545, 90, pdf.Regular, 10, pdf.Gray(0.4), "right")
	p.Line(50, 100, 545, 100, 0.5, pdf.Gray(0.8))
	p.Box(50, 110, 100, 20, pdf.Gray(0.95))
	d.Page().Text(50, 60, pdf.Regular, 10, pdf.Gray(0), "")
	return d
}

var streams = regexp.MustCompile(`(?s)/Length (\d+) >>\nstream\n`)

// unpacked returns all that is in the streams of a file.
func unpacked(t *testing.T, file []byte) string {
	t.Helper()
	var out strings.Builder
	for _, m := range streams.FindAllSubmatchIndex(file, -1) {
		n, _ := strconv.Atoi(string(file[m[2]:m[3]]))
		data := file[m[1] : m[1]+n]
		if !bytes.HasPrefix(file[m[1]+n:], []byte("\nendstream")) {
			t.Fatalf("a stream at %d does not end after %d bytes", m[1], n)
		}
		z, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			out.Write(data)
			continue
		}
		text, err := io.ReadAll(z)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(text)
	}
	return out.String()
}

func TestFile(t *testing.T) {
	d := sample()
	d.Invoice([]byte("<invoice/>"), "EN 16931")
	file := d.Bytes()
	if path := os.Getenv("INNKEEPER_TEST_PDF"); path != "" {
		if err := os.WriteFile(path, file, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	again := sample()
	again.Invoice([]byte("<invoice/>"), "EN 16931")
	if !bytes.Equal(file, again.Bytes()) {
		t.Error("the same document is another file")
	}

	// Each object is where the table at the end says.
	at := bytes.LastIndex(file, []byte("startxref\n"))
	start, _ := strconv.Atoi(strings.Fields(string(file[at:]))[1])
	rows := strings.Split(string(file[start:]), "\n")[2:]
	for i, row := range rows {
		if strings.HasPrefix(row, "trailer") {
			break
		}
		if i == 0 {
			continue
		}
		where, _ := strconv.Atoi(row[:10])
		if want := fmt.Sprintf("%d 0 obj\n", i); !bytes.HasPrefix(file[where:], []byte(want)) {
			t.Errorf("object %d is not at %d", i, where)
		}
	}
	all := unpacked(t, file)
	for _, want := range []string{"<invoice/>", "<fx:ConformanceLevel>EN 16931</fx:ConformanceLevel>", "Bill 1 &lt;&amp;&gt;", "2027-01-04T12:00:00+00:00"} {
		if !strings.Contains(all, want) {
			t.Errorf("the file has no %s", want)
		}
	}
	if strings.Contains(all, "{0:") || strings.Contains(all, "{1:") {
		t.Error("a letter has no number")
	}
	if n := len(file); n > 40_000 {
		t.Errorf("the file has %d bytes", n)
	}
}

func TestWrap(t *testing.T) {
	const width = 100
	for _, text := range []string{"", "one", "a few words that need more than one line, with\na second paragraph", strings.Repeat("W", 60), "short " + strings.Repeat("ab", 80) + " end"} {
		lines := pdf.Wrap(pdf.Regular, 10, width, text)
		for _, l := range lines {
			if w := pdf.TextWidth(pdf.Regular, 10, l); w > width {
				t.Errorf("%q is %.1f wide", l, w)
			}
		}
		if got, want := strings.Join(strings.Fields(strings.Join(lines, "")), ""), strings.Join(strings.Fields(text), ""); got != want {
			t.Errorf("%q became %q", text, lines)
		}
	}
	if got := pdf.Wrap(pdf.Regular, 10, 1000, "a\n\nb"); len(got) != 3 {
		t.Errorf("an empty line went: %q", got)
	}
	// Even a width in which nothing fits ends.
	if got := pdf.Wrap(pdf.Regular, 10, 1, "abc"); len(got) != 3 {
		t.Errorf("it is %q", got)
	}
}

func TestHas(t *testing.T) {
	for _, c := range "azÄßłőşțĐ€£¥₺₴ΑωЖіґ–—„“”‘’…№™ĳẞ\u00A0\u202F" {
		if !pdf.Has(c) && c != '\u202F' && c != 'ĳ' {
			t.Errorf("the fonts have no %q", c)
		}
	}
	if pdf.Has('漢') {
		t.Error("the fonts have Chinese")
	}
}
