// SPDX-License-Identifier: AGPL-3.0-only

// Package qr draws QR codes (ISO/IEC 18004): text as bytes, with the level M of error
// correction, up to version 13. That is what the banks' code for transfers asks for
// (ADR-0047, decision 13).
package qr

import "errors"

// ErrTooLong means that a text has no room in a code of version 13.
var ErrTooLong = errors.New("the text is too long for a QR code")

const largest = 13

// For the level M, by version: how many bytes of a block correct errors, and how many
// blocks there are.
var (
	correcting = [largest + 1]int{0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22}
	blocks     = [largest + 1]int{0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9}
)

// Code is a QR code. Around it belongs a border of four light modules.
type Code struct {
	// Size is how many modules each side has.
	Size int
	dark []bool
	// fixed are the modules that are no data.
	fixed []bool
	mask  int
}

// Dark reports whether a module is dark.
func (c *Code) Dark(x, y int) bool { return c.dark[y*c.Size+x] }

func (c *Code) set(x, y int, dark bool) {
	c.dark[y*c.Size+x], c.fixed[y*c.Size+x] = dark, true
}

// room is how many bytes a version has for data and correction, and for data alone.
func room(version int) (all, data int) {
	n := (16*version+128)*version + 64
	if version >= 2 {
		align := version/7 + 2
		n -= (25*align-10)*align - 55
		if version >= 7 {
			n -= 36
		}
	}
	all = n / 8
	return all, all - correcting[version]*blocks[version]
}

// Encode makes the smallest code that a text fits in.
func Encode(text []byte) (*Code, error) {
	for version := 1; version <= largest; version++ {
		length := 8 // bits for how long the text is
		if version >= 10 {
			length = 16
		}
		_, data := room(version)
		if 4+length+8*len(text) <= 8*data {
			return draw(version, bytesOf(version, pack(text, length, data))), nil
		}
	}
	return nil, ErrTooLong
}

// pack writes the text as bytes, with what says so before it, and fills the rest.
func pack(text []byte, length, size int) []byte {
	var bits []bool
	put := func(value, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, value>>i&1 == 1)
		}
	}
	put(0b0100, 4) // bytes
	put(len(text), length)
	for _, b := range text {
		put(int(b), 8)
	}
	put(0, min(4, 8*size-len(bits)))
	put(0, (8-len(bits)%8)%8)
	out := make([]byte, 0, size)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for _, bit := range bits[i : i+8] {
			b <<= 1
			if bit {
				b |= 1
			}
		}
		out = append(out, b)
	}
	for pad := byte(0xEC); len(out) < size; pad ^= 0xEC ^ 0x11 {
		out = append(out, pad)
	}
	return out
}

// times multiplies in the field that the correction counts in.
func times(a, b byte) byte {
	out := 0
	for i := 7; i >= 0; i-- {
		out = out<<1 ^ out>>7*0x11D
		out ^= int(b>>i&1) * int(a)
	}
	return byte(out) //nolint:gosec // eight bits
}

// correction returns the bytes that correct errors in a block (Reed and Solomon).
func correction(data []byte, n int) []byte {
	by := make([]byte, n)
	by[n-1] = 1
	root := byte(1)
	for range n {
		for j := range by {
			by[j] = times(by[j], root)
			if j+1 < n {
				by[j] ^= by[j+1]
			}
		}
		root = times(root, 2)
	}
	out := make([]byte, n)
	for _, b := range data {
		f := b ^ out[0]
		copy(out, out[1:])
		out[n-1] = 0
		for i := range out {
			out[i] ^= times(by[i], f)
		}
	}
	return out
}

// bytesOf puts the correction to each block, and takes a byte of each block in turn.
func bytesOf(version int, data []byte) []byte {
	all, _ := room(version)
	count, extra := blocks[version], correcting[version]
	short := count - all%count // blocks with a byte less than the others
	size := all/count - extra
	var parts, corrections [][]byte
	for i := range count {
		n := size
		if i >= short {
			n++
		}
		parts, corrections = append(parts, data[:n]), append(corrections, correction(data[:n], extra))
		data = data[n:]
	}
	var out []byte
	for i := range size + 1 {
		for _, p := range parts {
			if i < len(p) {
				out = append(out, p[i])
			}
		}
	}
	for i := range extra {
		for _, c := range corrections {
			out = append(out, c[i])
		}
	}
	return out
}

// aligned are the places of the small squares, on both axes.
func aligned(version int) []int {
	if version == 1 {
		return nil
	}
	n := version/7 + 2
	step := (version*8 + n*3 + 5) / (n*4 - 4) * 2
	out := make([]int, n)
	out[0] = 6
	for i, at := n-1, 4*version+10; i > 0; i, at = i-1, at-step {
		out[i] = at
	}
	return out
}

func far(a, b int) int { return max(a, -a, b, -b) }

func draw(version int, data []byte) *Code {
	size := 4*version + 17
	c := &Code{Size: size, dark: make([]bool, size*size), fixed: make([]bool, size*size)}
	for i := range size {
		c.set(6, i, i%2 == 0)
		c.set(i, 6, i%2 == 0)
	}
	for _, at := range [][2]int{{3, 3}, {size - 4, 3}, {3, size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				if x, y := at[0]+dx, at[1]+dy; x >= 0 && x < size && y >= 0 && y < size {
					d := far(dx, dy)
					c.set(x, y, d != 2 && d != 4)
				}
			}
		}
	}
	small := aligned(version)
	for i, x := range small {
		for j, y := range small {
			if last := len(small) - 1; i == 0 && j == 0 || i == 0 && j == last || i == last && j == 0 {
				continue // a large square is there
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					c.set(x+dx, y+dy, far(dx, dy) != 1)
				}
			}
		}
	}
	c.drawVersion(version)
	c.drawFormat(0) // it keeps the place
	c.fill(data)

	best, least := 0, -1
	for mask := range 8 {
		c.flip(mask)
		c.drawFormat(mask)
		if p := c.penalty(); least < 0 || p < least {
			best, least = mask, p
		}
		c.flip(mask) // twice is back
	}
	c.flip(best)
	c.drawFormat(best)
	c.mask = best
	return c
}

// drawFormat writes the level of correction and the mask, twice.
func (c *Code) drawFormat(mask int) {
	rest := mask // the level M is 00
	for range 10 {
		rest = rest<<1 ^ rest>>9*0x537
	}
	bits := (mask<<10 | rest) ^ 0x5412
	bit := func(i int) bool { return bits>>i&1 == 1 }
	for i := range 6 {
		c.set(8, i, bit(i))
	}
	c.set(8, 7, bit(6))
	c.set(8, 8, bit(7))
	c.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		c.set(14-i, 8, bit(i))
	}
	for i := range 8 {
		c.set(c.Size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		c.set(8, c.Size-15+i, bit(i))
	}
	c.set(8, c.Size-8, true)
}

func (c *Code) drawVersion(version int) {
	if version < 7 {
		return
	}
	rest := version
	for range 12 {
		rest = rest<<1 ^ rest>>11*0x1F25
	}
	bits := version<<12 | rest
	for i := range 18 {
		dark := bits>>i&1 == 1
		a, b := c.Size-11+i%3, i/3
		c.set(a, b, dark)
		c.set(b, a, dark)
	}
}

// fill writes the data in columns of two, up and down from the right.
func (c *Code) fill(data []byte) {
	i := 0
	for right := c.Size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := range c.Size {
			y := step
			if (right+1)&2 == 0 {
				y = c.Size - 1 - step
			}
			for _, x := range []int{right, right - 1} {
				if at := y*c.Size + x; !c.fixed[at] && i < 8*len(data) {
					c.dark[at] = data[i/8]>>(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

// flips says which modules of the data a mask turns.
func flips(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	}
	return ((x+y)%2+x*y%3)%2 == 0
}

func (c *Code) flip(mask int) {
	for y := range c.Size {
		for x := range c.Size {
			if at := y*c.Size + x; !c.fixed[at] && flips(mask, x, y) {
				c.dark[at] = !c.dark[at]
			}
		}
	}
}

// penalty says how hard a code is to read: long lines of one colour, squares, what looks
// like the large squares at the corners, and more of one colour than of the other.
func (c *Code) penalty() int {
	out, dark := 0, 0
	finder := [2][11]bool{
		{true, false, true, true, true, false, true, false, false, false, false},
		{false, false, false, false, true, false, true, true, true, false, true},
	}
	for _, at := range []func(a, b int) bool{func(a, b int) bool { return c.Dark(b, a) }, c.Dark} {
		for a := range c.Size {
			run := 0
			for b := range c.Size {
				if b > 0 && at(a, b) == at(a, b-1) {
					run++
				} else {
					run = 1
				}
				if run == 5 {
					out += 3
				} else if run > 5 {
					out++
				}
				for _, f := range finder {
					same := b+len(f) <= c.Size
					for i := 0; same && i < len(f); i++ {
						same = at(a, b+i) == f[i]
					}
					if same {
						out += 40
					}
				}
			}
		}
	}
	for y := range c.Size {
		for x := range c.Size {
			d := c.Dark(x, y)
			if d {
				dark++
			}
			if x > 0 && y > 0 && d == c.Dark(x-1, y) && d == c.Dark(x, y-1) && d == c.Dark(x-1, y-1) {
				out += 3
			}
		}
	}
	all := c.Size * c.Size
	off := 20*dark - 10*all
	return out + max(off, -off)/all*10
}
