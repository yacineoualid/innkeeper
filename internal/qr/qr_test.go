// SPDX-License-Identifier: AGPL-3.0-only

package qr

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

// read reads a code back, as a camera would: it looks at the format, takes the mask off,
// sorts the bytes into their blocks, and looks whether the correction finds an error.
func read(t *testing.T, c *Code) []byte {
	t.Helper()
	version := (c.Size - 17) / 4
	format := 0
	for i := range 6 {
		if c.Dark(8, i) {
			format |= 1 << i
		}
	}
	for i, at := range [][2]int{{8, 7}, {8, 8}, {7, 8}, {5, 8}, {4, 8}, {3, 8}, {2, 8}, {1, 8}, {0, 8}} {
		if c.Dark(at[0], at[1]) {
			format |= 1 << (6 + i)
		}
	}
	format ^= 0x5412
	mask := format >> 10 & 7
	if format>>13 != 0 || mask != c.mask {
		t.Fatalf("the format is %015b, for the mask %d", format, c.mask)
	}
	var bits []bool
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
				if !c.fixed[y*c.Size+x] {
					bits = append(bits, c.Dark(x, y) != flips(mask, x, y))
				}
			}
		}
	}
	all, size := room(version)
	raw := make([]byte, all)
	for i := range 8 * all {
		if bits[i] {
			raw[i/8] |= 1 << (7 - i%8)
		}
	}
	count, extra := blocks[version], correcting[version]
	parts := make([][]byte, count)
	long := all%count != 0
	for i := range size {
		// The last round is for the longer blocks alone, which are the last ones.
		at := i % count
		if long && i >= size/count*count {
			at = count - size%count + i%count
		}
		parts[at] = append(parts[at], raw[i])
	}
	var data []byte
	for i := range count {
		whole := append([]byte(nil), parts[i]...)
		for j := range extra {
			whole = append(whole, raw[size+j*count+i])
		}
		root := byte(1)
		for range extra {
			var s byte
			for _, b := range whole {
				s = times(s, root) ^ b
			}
			if s != 0 {
				t.Fatalf("block %d of version %d has an error", i, version)
			}
			root = times(root, 2)
		}
		data = append(data, parts[i]...)
	}
	if data[0]>>4 != 0b0100 {
		t.Fatalf("it is no text of bytes: %08b", data[0])
	}
	shift := func(at int) byte { return data[at]<<4 | data[at+1]>>4 }
	n, from := int(shift(0)), 1
	if version >= 10 {
		n, from = n<<8|int(shift(1)), 2
	}
	out := make([]byte, n)
	for i := range out {
		out[i] = shift(from + i)
	}
	return out
}

func TestEncode(t *testing.T) {
	long := []byte(strings.Repeat("Grüße an die Bank! 0123456789 ", 20))
	seen := map[int]bool{}
	for n := 0; n <= 331; n++ {
		c, err := Encode(long[:n])
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if got := read(t, c); !bytes.Equal(got, long[:n]) {
			t.Fatalf("%d bytes are read as %q", n, got)
		}
		seen[(c.Size-17)/4] = true
	}
	if len(seen) != largest {
		t.Errorf("only the versions %v came", seen)
	}
	if _, err := Encode(long[:332]); !errors.Is(err, ErrTooLong) {
		t.Errorf("332 bytes: %v", err)
	}
}

// TestKnown compares with the code that two other programs draw, the Python packages
// qrcodegen and qrcode.
func TestKnown(t *testing.T) {
	c, err := Encode([]byte("BCD\n002\n1\nSCT\n\nAda Hosting GmbH\nDE89370400440532013000\nEUR147.80\n\nRF64INV20270001"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for y := range c.Size {
		for x := range c.Size {
			if c.Dark(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		b.WriteByte('\n')
	}
	want, err := os.ReadFile("testdata/transfer.txt")
	if err != nil {
		t.Fatal(err)
	}
	if b.String() != string(want) {
		t.Errorf("it is\n%s", b.String())
	}
}
