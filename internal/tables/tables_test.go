package tables

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sample returns the tables of the rule set {A: "a", AB: "ab"} over bytes, with
// nine states so that the bits of Alive span two bytes. State 0 is the start; 1
// has read "a"; 2 has read "ab"; 3 is dead; 4 to 8 are not reached.
func sample() *Tables {
	t := &Tables{
		// Class 0 is every other byte, class 1 is 'a', class 2 is 'b'.
		Next: []int32{
			3, 1, 3, // 0
			3, 3, 2, // 1
			3, 3, 3, // 2
			3, 3, 3, // 3
			3, 3, 3, // 4
			3, 3, 3, // 5
			3, 3, 3, // 6
			3, 3, 3, // 7
			8, 8, 8, // 8
		},
		Accept: []int32{-1, 0, 1, -1, -1, -1, -1, -1, 1},
		Alive:  []bool{true, true, false, false, false, false, false, false, true},
	}
	t.Class['a'] = 1
	t.Class['b'] = 2
	return t
}

func TestRoundTrip(t *testing.T) {
	want := sample()
	s := Encode(7, want)

	version, ok := Version(s)
	require.True(t, ok)
	assert.Equal(t, uint64(7), version)

	got, err := Decode(s, 7)
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.Equal(t, 3, got.Classes())

	assert.Equal(t, s, Encode(7, got), "one set of tables has one encoding")
}

func TestVersion(t *testing.T) {
	_, ok := Version("")
	assert.False(t, ok, "an empty encoding")
	_, ok = Version("\x80")
	assert.False(t, ok, "an unfinished varint")

	big := string(binary.AppendUvarint(nil, 1<<40))
	version, ok := Version(big)
	require.True(t, ok)
	assert.Equal(t, uint64(1<<40), version)
}

func TestDecodeRefuses(t *testing.T) {
	good := Encode(1, sample())
	header := len(binary.AppendUvarint(nil, 1)) + Bytes

	// edit returns the encoding of sample after f changes its tables.
	edit := func(f func(t *Tables)) string {
		t := sample()
		f(t)
		return Encode(1, t)
	}

	tests := []struct {
		name string
		s    string
		want string
	}{
		{name: "empty", s: "", want: "end too early"},
		{name: "another version", s: Encode(2, sample()), want: "format version 2, want 1"},
		{name: "no class map", s: good[:header-1], want: "end too early"},
		{name: "no state", s: edit(func(t *Tables) { t.Next, t.Accept, t.Alive = nil, nil, nil }), want: "0 states"},
		{name: "too many states", s: good[:header] + "\xff\xff\x03", want: "65535 states"},
		{name: "next state out of range", s: edit(func(t *Tables) { t.Next[4] = 9 }), want: "next state 9 of entry 4"},
		{name: "short Alive", s: good[:len(good)-1], want: "end too early"},
		{name: "a byte after the end", s: good + "\x00", want: "1 bytes after their end"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(tt.s, 1)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}
