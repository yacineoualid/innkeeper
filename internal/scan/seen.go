// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"slices"
)

// Seen are the files that were harmless the last time, as numbers that change with the file,
// with where it is, and with what it was compared with.
type Seen struct {
	before []uint64 // in order
	now    []uint64
}

// ReadSeen reads what Write wrote.
func ReadSeen(r io.Reader) (*Seen, error) {
	in, s, b := bufio.NewReader(r), &Seen{}, [8]byte{}
	for {
		if _, err := io.ReadFull(in, b[:]); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		if len(s.before) > maxFiles {
			return nil, errors.New("too long")
		}
		s.before = append(s.before, binary.LittleEndian.Uint64(b[:]))
	}
	slices.Sort(s.before)
	return s, nil
}

// Write writes them down for the next time.
func (s *Seen) Write(w io.Writer) error {
	out, b := bufio.NewWriter(w), [8]byte{}
	for _, l := range [][]uint64{s.before, s.now} {
		for _, n := range l {
			binary.LittleEndian.PutUint64(b[:], n)
			if _, err := out.Write(b[:]); err != nil {
				return err
			}
		}
	}
	return out.Flush()
}

func (s *Seen) has(n uint64) bool {
	if _, ok := slices.BinarySearch(s.before, n); ok {
		s.now = append(s.now, n)
		return true
	}
	return false
}

func (s *Seen) add(n uint64) { s.now = append(s.now, n) }

// turn forgets the files that are gone.
func (s *Seen) turn() {
	slices.Sort(s.now)
	s.before, s.now = s.now, nil
}
