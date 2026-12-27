// SPDX-License-Identifier: AGPL-3.0-only

package pdf

import "math"

// Color is one of sRGB, each part from 0 to 1.
type Color struct{ R, G, B float64 }

// Gray is a colour between black (0) and white (1).
func Gray(v float64) Color { return Color{v, v, v} }

// colorProfile describes sRGB, as archives want to know what the colours mean. It is an ICC
// profile of version 2 with a matrix and one curve, from the numbers of IEC 61966-2-1.
func colorProfile() []byte {
	fixed := func(v float64) uint32 { return uint32(int32(math.Round(v * 65536))) } //nolint:gosec // two's complement, as the format has it
	xyz := func(x, y, z float64) []byte {
		out := append([]byte("XYZ "), 0, 0, 0, 0)
		for _, v := range []float64{x, y, z} {
			out = be.AppendUint32(out, fixed(v))
		}
		return out
	}
	const steps = 256
	curve := be.AppendUint32(append([]byte("curv"), 0, 0, 0, 0), steps)
	for i := range steps {
		v := float64(i) / (steps - 1)
		if v <= 0.04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+0.055)/1.055, 2.4)
		}
		curve = be.AppendUint16(curve, uint16(math.Round(v*65535)))
	}
	const name = "sRGB"
	desc := be.AppendUint32(append([]byte("desc"), 0, 0, 0, 0), uint32(len(name)+1))
	desc = append(desc, name...)
	desc = append(desc, make([]byte, 1+4+4+2+1+67)...) // no names in other scripts
	text := append([]byte("text\x00\x00\x00\x00"), "No rights reserved\x00"...)

	tags := []struct {
		name string
		data []byte
	}{
		{"desc", desc},
		{"cprt", text},
		{"wtpt", xyz(0.9642, 1, 0.8249)}, // D50, to which all is adapted
		{"rXYZ", xyz(0.4360747, 0.2225045, 0.0139322)},
		{"gXYZ", xyz(0.3850649, 0.7168786, 0.0971045)},
		{"bXYZ", xyz(0.1430804, 0.0606169, 0.7141733)},
		{"rTRC", curve},
		{"gTRC", curve},
		{"bTRC", curve},
	}
	table := be.AppendUint32(nil, uint32(len(tags))) //nolint:gosec // nine
	var body []byte
	at, last := 128+4+12*len(tags), 0
	for _, t := range tags {
		if t.name != "gTRC" && t.name != "bTRC" { // the same curve
			for len(body)%4 != 0 {
				body = append(body, 0)
			}
			last = at + len(body)
			body = append(body, t.data...)
		}
		table = append(table, t.name...)
		table = be.AppendUint32(table, uint32(last))        //nolint:gosec // small
		table = be.AppendUint32(table, uint32(len(t.data))) //nolint:gosec // small
	}
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	head := make([]byte, 128)
	be.PutUint32(head, uint32(128+len(table)+len(body))) //nolint:gosec // small
	be.PutUint32(head[8:], 0x02100000)
	copy(head[12:], "mntrRGB XYZ ")
	for i, v := range []uint16{2026, 1, 1, 0, 0, 0} {
		be.PutUint16(head[24+2*i:], v)
	}
	copy(head[36:], "acsp")
	for i, v := range []float64{0.9642, 1, 0.8249} {
		be.PutUint32(head[68+4*i:], fixed(v))
	}
	return append(append(head, table...), body...)
}
