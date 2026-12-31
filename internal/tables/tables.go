// Package tables is the encoding of the tables of a generated matcher: the
// string that generated code passes to matcher.Register of package
// exp/matcher (docs/specs/production-mode.md, "Generated code and the
// fingerprint"). Package rules/core encodes the combined automaton of a rule
// set with Encode, and the scanner decodes it with Decode, once, when the code
// registers it. The layout stays private to this module: no exported name of a
// public package describes it.
//
// An encoding starts with the version of its format: codeFormatVersion of
// package rules/core, which also enters the fingerprint of the rule set. Version
// reads it without decoding the rest, so a scanner can ignore an encoding of
// another format instead of failing on it.
//
// The layout, in order, with each number an unsigned varint
// (encoding/binary.AppendUvarint) unless it says otherwise:
//
//   - the version of the format;
//   - the class of each of the 256 byte values, one byte each;
//   - the number of states;
//   - the next state of each state on each class, state by state: states
//     times classes numbers, where classes is the largest class plus one;
//   - the accepting rule of each state plus one, so that 0 is no rule;
//   - whether each state is alive, one bit for each state, low bit first.
//
// Nothing follows. One set of tables has one encoding.
//
// The package imports only the standard library.
package tables

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Bytes is the number of byte values, the alphabet of an automaton.
const Bytes = 256

// Tables are the tables of the combined automaton of a rule set. State 0 is the
// start state.
type Tables struct {
	// Class is the class of each byte value.
	Class [Bytes]uint8

	// Next is the state after each class in each state: Next[st*Classes() + c].
	Next []int32

	// Accept is, for each state, the index of the first registered rule that
	// accepts there, or -1.
	Accept []int32

	// Alive tells, for each state, whether a rule can read another byte.
	Alive []bool
}

// Classes returns the number of byte classes: the largest class plus one.
func (t *Tables) Classes() int {
	classes := 0
	for _, c := range t.Class {
		classes = max(classes, int(c)+1)
	}
	return classes
}

// Encode returns the encoding of t in the format version. t must be valid, as
// Decode checks it.
func Encode(version uint64, t *Tables) string {
	b := binary.AppendUvarint(nil, version)
	b = append(b, t.Class[:]...)
	b = binary.AppendUvarint(b, uint64(len(t.Accept)))

	for _, st := range t.Next {
		b = binary.AppendUvarint(b, uint64(st))
	}
	for _, rule := range t.Accept {
		b = binary.AppendUvarint(b, uint64(rule+1))
	}

	alive := make([]byte, (len(t.Alive)+7)/8)
	for st, ok := range t.Alive {
		if ok {
			alive[st/8] |= 1 << (st % 8)
		}
	}
	b = append(b, alive...)

	return string(b)
}

// Version returns the format version of the encoding s. ok is false when s does
// not start with one.
func Version(s string) (version uint64, ok bool) {
	head := s[:min(len(s), binary.MaxVarintLen64)]
	version, n := binary.Uvarint([]byte(head))
	return version, n > 0
}

// errShort is the error of an encoding that ends too early.
var errShort = errors.New("the tables end too early")

// decoder reads the numbers of an encoding in order.
type decoder struct {
	b   []byte
	err error
}

// uvarint reads one number. After an error it returns 0.
func (d *decoder) uvarint() uint64 {
	if d.err != nil {
		return 0
	}
	v, n := binary.Uvarint(d.b)
	if n <= 0 {
		d.err = errShort
		return 0
	}
	d.b = d.b[n:]
	return v
}

// bytes reads n bytes. After an error it returns nil.
func (d *decoder) bytes(n int) []byte {
	if d.err != nil {
		return nil
	}
	if n > len(d.b) {
		d.err = errShort
		return nil
	}
	b := d.b[:n]
	d.b = d.b[n:]
	return b
}

// Decode returns the tables that s encodes in the format version. It fails when
// s is of another version, or when it does not describe an automaton: a short or
// long encoding, no state, or a next state or a rule out of range.
func Decode(s string, version uint64) (*Tables, error) {
	d := &decoder{b: []byte(s)}

	if v := d.uvarint(); d.err == nil && v != version {
		return nil, fmt.Errorf("the tables are of format version %d, want %d", v, version)
	}

	t := &Tables{}
	copy(t.Class[:], d.bytes(Bytes))
	classes := t.Classes()

	states := d.uvarint()
	if d.err == nil && (states == 0 || states > uint64(len(d.b))) {
		// Each state takes at least one byte for each class, so a count
		// beyond the bytes left is malformed, and no table is allocated for it.
		return nil, fmt.Errorf("the tables have %d states, for %d bytes", states, len(d.b))
	}

	entries := int(states) * classes
	t.Next = make([]int32, 0, entries)
	for i := 0; i < entries; i++ {
		st := d.uvarint()
		if d.err == nil && st >= states {
			return nil, fmt.Errorf("the next state %d of entry %d is out of the %d states", st, i, states)
		}
		t.Next = append(t.Next, int32(st))
	}

	t.Accept = make([]int32, 0, states)
	for st := 0; st < int(states); st++ {
		rule := d.uvarint()
		if d.err == nil && rule > 1<<31-1 {
			return nil, fmt.Errorf("the rule %d of state %d is out of range", rule, st)
		}
		t.Accept = append(t.Accept, int32(rule)-1)
	}

	alive := d.bytes((int(states) + 7) / 8)
	t.Alive = make([]bool, states)
	for st := range t.Alive {
		if d.err == nil {
			t.Alive[st] = alive[st/8]&(1<<(st%8)) != 0
		}
	}

	switch {
	case d.err != nil:
		return nil, d.err
	case len(d.b) > 0:
		return nil, fmt.Errorf("the tables have %d bytes after their end", len(d.b))
	}
	return t, nil
}
