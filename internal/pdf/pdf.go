// SPDX-License-Identifier: AGPL-3.0-only

// Package pdf writes the papers that Innkeeper gives to people, such as bills (ADR-0047,
// decisions 9 and 10): text, lines and boxes on pages of A4, with files inside. What it
// writes is PDF/A-3b, which archives take: the fonts and the meaning of the colours are in
// the file, and it says of itself what it is.
//
// The same document is the same file, to the byte.
package pdf

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// The size of a page of A4, in points, of which 72 are an inch.
const (
	Width  = 595.28
	Height = 841.89
	// MM is a millimetre.
	MM = 72 / 25.4
)

// Info says what a document is.
type Info struct {
	Title, Author, Subject string
	// Language is that of the text, such as "en".
	Language string
	// Producer is the program that made it.
	Producer string
	Made     time.Time
}

// File is one inside a document.
type File struct {
	Name, Type, About string
	Data              []byte
}

// Doc is a document that is being written.
type Doc struct {
	info  Info
	pages []*Page
	files []File
	// data is about the file inside that has the document's data; empty for none.
	data string
	used [fontCount]map[rune]bool
}

// Page is a page of a document. Its places are counted in points from the top left corner.
type Page struct {
	doc *Doc
	out bytes.Buffer
}

// New begins a document.
func New(info Info) *Doc {
	d := &Doc{info: info}
	d.info.Made = info.Made.UTC().Truncate(time.Second)
	for i := range d.used {
		d.used[i] = map[rune]bool{}
	}
	return d
}

// Page adds a page.
func (d *Doc) Page() *Page {
	p := &Page{doc: d}
	d.pages = append(d.pages, p)
	return p
}

// Pages returns the pages, such as to number them at the end.
func (d *Doc) Pages() []*Page { return d.pages }

// Invoice puts the data of an invoice into the document, as Factur-X and ZUGFeRD have it.
// Level is how much of an invoice the data has, such as "EN 16931".
func (d *Doc) Invoice(data []byte, level string) {
	d.files = append(d.files, File{Name: "factur-x.xml", Type: "text/xml", About: "The data of this invoice", Data: data})
	d.data = level
}

// Has reports whether the fonts have a character.
func Has(c rune) bool { return Regular.face().glyphs[c] != 0 }

// clean leaves the characters that the fonts have. A question mark stands for any other.
func clean(text string) []rune {
	out := []rune(text)
	for i, c := range out {
		if !Has(c) {
			out[i] = '?'
		}
	}
	return out
}

// TextWidth is how wide a text is.
func TextWidth(f Font, size float64, text string) float64 {
	w := 0.0
	for _, c := range clean(text) {
		w += f.face().width(c)
	}
	return w * size / 1000
}

// Wrap breaks a text into lines that are not wider than a width: between words, and within
// a word that is wider alone.
func Wrap(f Font, size, width float64, text string) []string {
	var out []string
	for _, paragraph := range strings.Split(text, "\n") {
		line := ""
		for _, word := range strings.Fields(paragraph) {
			if with := strings.TrimLeft(line+" "+word, " "); TextWidth(f, size, with) <= width {
				line = with
				continue
			}
			if line != "" {
				out = append(out, line)
			}
			// What does not fit on a line of its own is cut.
			letters := []rune(word)
			for len(letters) > 1 && TextWidth(f, size, string(letters)) > width {
				n := 1
				for TextWidth(f, size, string(letters[:n+1])) <= width {
					n++
				}
				out, letters = append(out, string(letters[:n])), letters[n:]
			}
			line = string(letters)
		}
		out = append(out, line)
	}
	return out
}

func num(v float64) string {
	s := strconv.FormatFloat(v, 'f', 3, 64)
	return strings.TrimRight(strings.TrimRight(s, "0"), ".")
}

func (c Color) set(op string) string {
	return num(c.R) + " " + num(c.G) + " " + num(c.B) + " " + op + "\n"
}

// Text writes a text, whose line is at y.
func (p *Page) Text(x, y float64, f Font, size float64, color Color, text string) {
	letters := clean(text)
	if len(letters) == 0 {
		return
	}
	fmt.Fprintf(&p.out, "BT\n%s/F%d %s Tf\n%s %s Td\n<", color.set("rg"), f, num(size), num(x), num(Height-y))
	for _, c := range letters {
		p.doc.used[f][c] = true
		// Which number it has in the file is known only at the end, so its own stands here.
		fmt.Fprintf(&p.out, "{%d:%04X}", f, c)
	}
	p.out.WriteString("> Tj\nET\n")
}

// TextRight writes a text that ends at x.
func (p *Page) TextRight(x, y float64, f Font, size float64, color Color, text string) {
	p.Text(x-TextWidth(f, size, text), y, f, size, color, text)
}

// Line draws a line.
func (p *Page) Line(x1, y1, x2, y2, width float64, color Color) {
	fmt.Fprintf(&p.out, "%s%s w\n%s %s m\n%s %s l\nS\n", color.set("RG"), num(width), num(x1), num(Height-y1), num(x2), num(Height-y2))
}

// Rect is a rectangle, whose top left corner is at X and Y.
type Rect struct{ X, Y, Width, Height float64 }

// Box fills a rectangle.
func (p *Page) Box(x, y, width, height float64, color Color) {
	p.Boxes(color, []Rect{{x, y, width, height}})
}

// Boxes fills rectangles at once, so that no line shows between two that touch.
func (p *Page) Boxes(color Color, all []Rect) {
	if len(all) == 0 {
		return
	}
	p.out.WriteString(color.set("rg"))
	for _, r := range all {
		fmt.Fprintf(&p.out, "%s %s %s %s re\n", num(r.X), num(Height-r.Y-r.Height), num(r.Width), num(r.Height))
	}
	p.out.WriteString("f\n")
}

// writer puts the objects of a file together.
type writer struct {
	bytes.Buffer
	at []int
}

// object writes an object, and returns its number.
func (w *writer) object(body string) int {
	w.at = append(w.at, w.Len())
	fmt.Fprintf(w, "%d 0 obj\n%s\nendobj\n", len(w.at), body)
	return len(w.at)
}

// stream writes an object with data. Packed data is smaller.
func (w *writer) stream(dict string, data []byte, packed bool) int {
	if packed {
		var b bytes.Buffer
		z := zlib.NewWriter(&b)
		_, _ = z.Write(data) // a buffer takes all
		_ = z.Close()
		data, dict = b.Bytes(), dict+" /Filter /FlateDecode"
	}
	w.at = append(w.at, w.Len())
	fmt.Fprintf(w, "%d 0 obj\n<< %s /Length %d >>\nstream\n", len(w.at), strings.TrimSpace(dict), len(data))
	_, _ = w.Write(data)
	_, _ = w.WriteString("\nendstream\nendobj\n")
	return len(w.at)
}

// text is a text outside of pages, such as the title.
func text(s string) string {
	out := []byte{0xFE, 0xFF}
	for _, u := range utf16.Encode([]rune(s)) {
		out = be.AppendUint16(out, u)
	}
	return "<" + strings.ToUpper(hex.EncodeToString(out)) + ">"
}

func ref(n int) string { return strconv.Itoa(n) + " 0 R" }

func date(t time.Time) string { return "(D:" + t.Format("20060102150405") + "+00'00')" }

// Bytes returns the file.
func (d *Doc) Bytes() []byte {
	w := &writer{}
	// Four characters above 127 tell programs that this is no text.
	_, _ = w.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
	var numbers [fontCount]map[rune]int
	fonts := ""
	for f := range fontCount {
		if len(d.used[f]) == 0 {
			continue
		}
		var id int
		id, numbers[f] = d.font(w, f)
		fonts += fmt.Sprintf(" /F%d %s", f, ref(id))
	}
	// The pages name the object that lists them, which comes after them.
	tree := len(w.at) + 2*len(d.pages) + 1
	kids := make([]string, len(d.pages))
	for i, p := range d.pages {
		content := w.stream("", p.content(numbers), true)
		kids[i] = ref(w.object(fmt.Sprintf("<< /Type /Page /Parent %s /MediaBox [0 0 %s %s] /Resources << /Font <<%s >> >> /Contents %s >>", ref(tree), num(Width), num(Height), fonts, ref(content))))
	}
	w.object(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids)))

	profile := w.stream("/N 3", colorProfile(), true)
	intent := w.object("<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB) /Info (sRGB) /DestOutputProfile " + ref(profile) + " >>")
	meta := w.stream("/Type /Metadata /Subtype /XML", d.metadata(), false)
	root := fmt.Sprintf("<< /Type /Catalog /Pages %s /Lang %s /Metadata %s /OutputIntents [%s]", ref(tree), text(d.info.Language), ref(meta), ref(intent))
	if len(d.files) > 0 {
		var names, all []string
		for _, f := range d.files {
			data := w.stream(fmt.Sprintf("/Type /EmbeddedFile /Subtype /%s /Params << /ModDate %s /Size %d >>", strings.ReplaceAll(f.Type, "/", "#2F"), date(d.info.Made), len(f.Data)), f.Data, true)
			spec := w.object(fmt.Sprintf("<< /Type /Filespec /F %s /UF %s /Desc %s /AFRelationship /Alternative /EF << /F %s /UF %s >> >>", text(f.Name), text(f.Name), text(f.About), ref(data), ref(data)))
			names, all = append(names, text(f.Name)+" "+ref(spec)), append(all, ref(spec))
		}
		root += fmt.Sprintf(" /Names << /EmbeddedFiles << /Names [%s] >> >> /AF [%s]", strings.Join(names, " "), strings.Join(all, " "))
	}
	catalog := w.object(root + " >>")
	about := w.object(fmt.Sprintf("<< /Title %s /Author %s /Subject %s /Producer %s /CreationDate %s /ModDate %s >>",
		text(d.info.Title), text(d.info.Author), text(d.info.Subject), text(d.info.Producer), date(d.info.Made), date(d.info.Made)))

	hash := sha256.Sum256(w.Bytes())
	id := "<" + strings.ToUpper(hex.EncodeToString(hash[:16])) + ">"
	start := w.Len()
	fmt.Fprintf(w, "xref\n0 %d\n0000000000 65535 f \n", len(w.at)+1)
	for _, at := range w.at {
		fmt.Fprintf(w, "%010d 00000 n \n", at)
	}
	fmt.Fprintf(w, "trailer\n<< /Size %d /Root %s /Info %s /ID [%s %s] >>\nstartxref\n%d\n%%%%EOF\n", len(w.at)+1, ref(catalog), ref(about), id, id, start)
	return w.Bytes()
}

// content is what is on a page, with the number that each letter has in its font.
func (p *Page) content(numbers [fontCount]map[rune]int) []byte {
	var out bytes.Buffer
	rest := p.out.Bytes()
	for {
		i := bytes.IndexByte(rest, '{')
		if i < 0 {
			out.Write(rest)
			return out.Bytes()
		}
		end := i + bytes.IndexByte(rest[i:], '}')
		c, _ := strconv.ParseInt(string(rest[i+3:end]), 16, 32) // written by Text
		out.Write(rest[:i])
		fmt.Fprintf(&out, "%04X", numbers[rest[i+1]-'0'][rune(c)])
		rest = rest[end+1:]
	}
}

// font writes the letters of a font that the document uses, and returns their numbers.
func (d *Doc) font(w *writer, f Font) (int, map[rune]int) {
	face := f.face()
	letters := make([]rune, 0, len(d.used[f]))
	for c := range d.used[f] {
		letters = append(letters, c)
	}
	slices.Sort(letters)
	numbers := map[rune]int{}
	var widths, unicode strings.Builder
	for i, c := range letters {
		numbers[c] = i + 1
		widths.WriteString(num(face.width(c)) + " ")
	}
	// How to get from the numbers back to the letters, to search and to copy. A block has
	// 100 lines at most.
	unicode.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	for block := range slices.Chunk(letters, 100) {
		fmt.Fprintf(&unicode, "%d beginbfchar\n", len(block))
		for _, c := range block {
			fmt.Fprintf(&unicode, "<%04X> <%04X>\n", numbers[c], c)
		}
		unicode.WriteString("endbfchar\n")
	}
	unicode.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")

	// Six letters before the name say which part of the font it is.
	hash, tag := sha256.Sum256([]byte(string(letters))), ""
	for _, b := range hash[:6] {
		tag += string(rune('A' + b%26))
	}
	name := tag + "+" + face.name
	program := face.subset(letters)
	file := w.stream(fmt.Sprintf("/Length1 %d", len(program)), program, true)
	head, hhea, os2 := face.tables["head"], face.tables["hhea"], face.tables["OS/2"]
	signed := func(b []byte) string {
		return num(float64(int16(be.Uint16(b))) * 1000 / float64(face.units)) //nolint:gosec // two's complement, as the format has it
	}
	weight := map[Font]int{Regular: 80, Bold: 140}[f]
	desc := w.object(fmt.Sprintf("<< /Type /FontDescriptor /FontName /%s /Flags 4 /FontBBox [%s %s %s %s] /ItalicAngle 0 /Ascent %s /Descent %s /CapHeight %s /StemV %d /FontFile2 %s >>",
		name, signed(head[36:]), signed(head[38:]), signed(head[40:]), signed(head[42:]), signed(hhea[4:]), signed(hhea[6:]), signed(os2[88:]), weight, ref(file)))
	inner := w.object(fmt.Sprintf("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor %s /CIDToGIDMap /Identity /DW %s /W [1 [%s]] >>",
		name, ref(desc), num(face.width(0)), strings.TrimSpace(widths.String())))
	back := w.stream("", []byte(unicode.String()), true)
	return w.object(fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [%s] /ToUnicode %s >>", name, ref(inner), ref(back))), numbers
}

// metadata is what the document says of itself, for programs (XMP).
func (d *Doc) metadata() []byte {
	esc := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s)) // a builder takes all
		return b.String()
	}
	at := d.info.Made.Format("2006-01-02T15:04:05+00:00")
	var b strings.Builder
	b.WriteString("<?xpacket begin=\"\uFEFF\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">\n<rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\">\n")
	fmt.Fprintf(&b, `<rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/"><pdfaid:part>3</pdfaid:part><pdfaid:conformance>B</pdfaid:conformance></rdf:Description>
<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:format>application/pdf</dc:format><dc:title><rdf:Alt><rdf:li xml:lang="x-default">%s</rdf:li></rdf:Alt></dc:title><dc:creator><rdf:Seq><rdf:li>%s</rdf:li></rdf:Seq></dc:creator><dc:description><rdf:Alt><rdf:li xml:lang="x-default">%s</rdf:li></rdf:Alt></dc:description><dc:language><rdf:Bag><rdf:li>%s</rdf:li></rdf:Bag></dc:language></rdf:Description>
<rdf:Description rdf:about="" xmlns:pdf="http://ns.adobe.com/pdf/1.3/"><pdf:Producer>%s</pdf:Producer></rdf:Description>
<rdf:Description rdf:about="" xmlns:xmp="http://ns.adobe.com/xap/1.0/"><xmp:CreateDate>%s</xmp:CreateDate><xmp:ModifyDate>%s</xmp:ModifyDate></rdf:Description>
`, esc(d.info.Title), esc(d.info.Author), esc(d.info.Subject), esc(d.info.Language), esc(d.info.Producer), at, at)
	if d.data != "" {
		b.WriteString(invoiceSchema)
		fmt.Fprintf(&b, `<rdf:Description rdf:about="" xmlns:fx="urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#"><fx:DocumentType>INVOICE</fx:DocumentType><fx:DocumentFileName>factur-x.xml</fx:DocumentFileName><fx:Version>1.0</fx:Version><fx:ConformanceLevel>%s</fx:ConformanceLevel></rdf:Description>
`, esc(d.data))
	}
	b.WriteString("</rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>")
	return []byte(b.String())
}

// invoiceSchema explains the four properties of Factur-X, as PDF/A wants it for all that it
// does not know itself.
const invoiceSchema = `<rdf:Description rdf:about="" xmlns:pdfaExtension="http://www.aiim.org/pdfa/ns/extension/" xmlns:pdfaSchema="http://www.aiim.org/pdfa/ns/schema#" xmlns:pdfaProperty="http://www.aiim.org/pdfa/ns/property#"><pdfaExtension:schemas><rdf:Bag><rdf:li rdf:parseType="Resource"><pdfaSchema:schema>Factur-X PDFA Extension Schema</pdfaSchema:schema><pdfaSchema:namespaceURI>urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#</pdfaSchema:namespaceURI><pdfaSchema:prefix>fx</pdfaSchema:prefix><pdfaSchema:property><rdf:Seq>
<rdf:li rdf:parseType="Resource"><pdfaProperty:name>DocumentFileName</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The name of the embedded XML document</pdfaProperty:description></rdf:li>
<rdf:li rdf:parseType="Resource"><pdfaProperty:name>DocumentType</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The type of the hybrid document in capital letters, e.g. INVOICE or ORDER</pdfaProperty:description></rdf:li>
<rdf:li rdf:parseType="Resource"><pdfaProperty:name>Version</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The actual version of the standard applying to the embedded XML document</pdfaProperty:description></rdf:li>
<rdf:li rdf:parseType="Resource"><pdfaProperty:name>ConformanceLevel</pdfaProperty:name><pdfaProperty:valueType>Text</pdfaProperty:valueType><pdfaProperty:category>external</pdfaProperty:category><pdfaProperty:description>The conformance level of the embedded XML document</pdfaProperty:description></rdf:li>
</rdf:Seq></pdfaSchema:property></rdf:li></rdf:Bag></pdfaExtension:schemas></rdf:Description>
`
