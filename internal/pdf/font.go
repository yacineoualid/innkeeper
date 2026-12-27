// SPDX-License-Identifier: AGPL-3.0-only

package pdf

import (
	"embed"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// The fonts are Noto Sans (SIL Open Font License 1.1, fonts/OFL.txt), with the letters of
// Latin, Greek and Cyrillic. fonts/README.md says how they were made.
//
//go:embed fonts/*.ttf
var fontFiles embed.FS

// Font is one of the fonts that a document can use.
type Font int

// The fonts.
const (
	Regular Font = iota
	Bold
	fontCount
)

var fontNames = [fontCount]string{"NotoSans-Regular", "NotoSans-Bold"}

// typeface is what is read of a TrueType font.
type typeface struct {
	name   string
	tables map[string][]byte
	// glyphs has the glyph of each character.
	glyphs map[rune]uint16
	// loca has where each glyph begins in glyf, and one more for the end.
	loca  []uint32
	units int
	// widths are of the glyphs, in the font's units.
	widths []uint16
}

var typefaces = sync.OnceValues(func() ([fontCount]*typeface, error) {
	var out [fontCount]*typeface
	for i, name := range fontNames {
		data, err := fontFiles.ReadFile("fonts/" + name + ".ttf")
		if err != nil {
			return out, err
		}
		if out[i], err = readFont(name, data); err != nil {
			return out, fmt.Errorf("the font %s: %w", name, err)
		}
	}
	return out, nil
})

// face is a font of this package, which its tests read.
func (f Font) face() *typeface {
	all, err := typefaces()
	if err != nil {
		panic(err)
	}
	return all[f]
}

var be = binary.BigEndian

// readFont reads a TrueType font that has the tables which we ask for.
func readFont(name string, data []byte) (*typeface, error) {
	if len(data) < 12 {
		return nil, errors.New("it is too short")
	}
	f := &typeface{name: name, tables: map[string][]byte{}, glyphs: map[rune]uint16{}}
	for i := range int(be.Uint16(data[4:])) {
		row := data[12+16*i:]
		from, size := be.Uint32(row[8:]), be.Uint32(row[12:])
		f.tables[string(row[:4])] = data[from : from+size]
	}
	for _, t := range []string{"head", "hhea", "maxp", "hmtx", "loca", "glyf", "cmap", "OS/2"} {
		if f.tables[t] == nil {
			return nil, fmt.Errorf("it has no table %s", t)
		}
	}
	head := f.tables["head"]
	f.units = int(be.Uint16(head[18:]))
	count := int(be.Uint16(f.tables["maxp"][4:]))
	long := be.Uint16(head[50:]) == 1
	for i := range count + 1 {
		if long {
			f.loca = append(f.loca, be.Uint32(f.tables["loca"][4*i:]))
		} else {
			f.loca = append(f.loca, 2*uint32(be.Uint16(f.tables["loca"][2*i:])))
		}
	}
	hmtx, metrics := f.tables["hmtx"], int(be.Uint16(f.tables["hhea"][34:]))
	for i := range count {
		f.widths = append(f.widths, be.Uint16(hmtx[4*min(i, metrics-1):]))
	}
	return f, f.readCharacters()
}

// readCharacters reads the table cmap, in the format 4 that every font has.
func (f *typeface) readCharacters() error {
	cmap := f.tables["cmap"]
	for i := range int(be.Uint16(cmap[2:])) {
		t := cmap[be.Uint32(cmap[4+8*i+4:]):]
		if be.Uint16(t) != 4 {
			continue
		}
		n := int(be.Uint16(t[6:])) // twice the number of segments
		ends, starts, deltas, offsets := t[14:], t[16+n:], t[16+2*n:], t[16+3*n:]
		for s := 0; s < n; s += 2 {
			start, end := int(be.Uint16(starts[s:])), int(be.Uint16(ends[s:]))
			delta, offset := int(be.Uint16(deltas[s:])), int(be.Uint16(offsets[s:]))
			for c := start; c <= end && c != 0xFFFF; c++ {
				g := c
				if offset != 0 {
					if g = int(be.Uint16(offsets[s+offset+2*(c-start):])); g == 0 {
						continue
					}
				}
				if g = (g + delta) & 0xFFFF; g != 0 {
					f.glyphs[rune(c)] = uint16(g) //nolint:gosec // 16 bits
				}
			}
		}
		return nil
	}
	return errors.New("it has no table of characters that we read")
}

// width is that of a character, in thousandths of the size.
func (f *typeface) width(c rune) float64 {
	return float64(f.widths[f.glyphs[c]]) * 1000 / float64(f.units)
}

// glyph is the outline of a glyph; empty for one like the space.
func (f *typeface) glyph(g uint16) []byte { return f.tables["glyf"][f.loca[g]:f.loca[g+1]] }

const (
	argsAreWords = 1 << 0
	hasScale     = 1 << 3
	moreParts    = 1 << 5
	hasTwoScales = 1 << 6
	hasMatrix    = 1 << 7
)

// parts returns where the numbers of the glyphs are that a glyph is made of, such as "a"
// and the dots of "ä".
func parts(outline []byte) []int {
	if len(outline) == 0 || int16(be.Uint16(outline)) >= 0 { //nolint:gosec // below zero says that it has parts
		return nil
	}
	var out []int
	for at := 10; ; {
		flags := be.Uint16(outline[at:])
		out = append(out, at+2)
		at += 6
		if flags&argsAreWords != 0 {
			at += 2
		}
		switch {
		case flags&hasScale != 0:
			at += 2
		case flags&hasTwoScales != 0:
			at += 4
		case flags&hasMatrix != 0:
			at += 8
		}
		if flags&moreParts == 0 {
			return out
		}
	}
}

// subset makes a font with some characters alone: the first is number 1, and so on. It has
// only what a PDF needs.
func (f *typeface) subset(characters []rune) []byte {
	old := []uint16{0} // the box for what is missing
	for _, c := range characters {
		old = append(old, f.glyphs[c])
	}
	number := map[uint16]uint16{}
	for i, g := range old {
		if _, ok := number[g]; !ok {
			number[g] = uint16(i) //nolint:gosec // few
		}
	}
	var glyf, loca, hmtx []byte
	for i := 0; i < len(old); i++ {
		loca = be.AppendUint32(loca, uint32(len(glyf))) //nolint:gosec // small
		outline := slices.Clone(f.glyph(old[i]))
		for _, at := range parts(outline) {
			part := be.Uint16(outline[at:])
			to, ok := number[part]
			if !ok {
				to = uint16(len(old)) //nolint:gosec // few
				number[part], old = to, append(old, part)
			}
			be.PutUint16(outline[at:], to)
		}
		for len(outline)%4 != 0 {
			outline = append(outline, 0)
		}
		glyf = append(glyf, outline...)
		hmtx = be.AppendUint16(hmtx, f.widths[old[i]])
		hmtx = append(hmtx, f.leftSide(old[i])...)
	}
	loca = be.AppendUint32(loca, uint32(len(glyf))) //nolint:gosec // small
	head, hhea, maxp := slices.Clone(f.tables["head"]), slices.Clone(f.tables["hhea"]), slices.Clone(f.tables["maxp"])
	be.PutUint32(head[8:], 0)                 // the sum, which join works out
	be.PutUint16(head[50:], 1)                // long loca
	be.PutUint16(hhea[34:], uint16(len(old))) //nolint:gosec // few
	be.PutUint16(maxp[4:], uint16(len(old)))  //nolint:gosec // few
	return join(map[string][]byte{"glyf": glyf, "head": head, "hhea": hhea, "hmtx": hmtx, "loca": loca, "maxp": maxp})
}

// leftSide is the space to the left of a glyph, as hmtx has it.
func (f *typeface) leftSide(g uint16) []byte {
	hmtx, metrics := f.tables["hmtx"], int(be.Uint16(f.tables["hhea"][34:]))
	if int(g) < metrics {
		return hmtx[4*int(g)+2:][:2]
	}
	return hmtx[4*metrics+2*(int(g)-metrics):][:2]
}

func sum(data []byte) uint32 {
	var out uint32
	for i := 0; i < len(data); i += 4 {
		var word [4]byte
		copy(word[:], data[i:])
		out += be.Uint32(word[:])
	}
	return out
}

// join writes a font file with these tables.
func join(tables map[string][]byte) []byte {
	names := make([]string, 0, len(tables))
	for n := range tables {
		names = append(names, n)
	}
	slices.Sort(names)
	power := 1
	for 2*power <= len(names) {
		power *= 2
	}
	log := 0
	for 1<<(log+1) <= power {
		log++
	}
	out := be.AppendUint32(nil, 0x00010000)
	for _, n := range []int{len(names), 16 * power, log, 16 * (len(names) - power)} {
		out = be.AppendUint16(out, uint16(n)) //nolint:gosec // few
	}
	at := 12 + 16*len(names)
	var body []byte
	head := 0
	for _, n := range names {
		t := tables[n]
		if n == "head" {
			head = at + len(body)
		}
		out = append(out, n...)
		out = be.AppendUint32(out, sum(t))
		out = be.AppendUint32(out, uint32(at+len(body))) //nolint:gosec // small
		out = be.AppendUint32(out, uint32(len(t)))       //nolint:gosec // small
		body = append(body, t...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	out = append(out, body...)
	be.PutUint32(out[head+8:], 0xB1B0AFBA-sum(out))
	return out
}
