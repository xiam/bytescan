package core

import (
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestNormalizeRuneSetExcludesSurrogates(t *testing.T) {
	rs := normalizeRuneSet([]runeRange{{lo: -5, hi: unicode.MaxRune + 10}})
	if len(rs) != 2 {
		t.Fatalf("got %d ranges, want 2: %+v", len(rs), rs)
	}
	if rs[0] != (runeRange{lo: 0, hi: 0xD7FF}) || rs[1] != (runeRange{lo: 0xE000, hi: unicode.MaxRune}) {
		t.Fatalf("unexpected ranges: %+v", rs)
	}

	// Pure surrogate range normalizes to empty.
	if got := normalizeRuneSet([]runeRange{{lo: 0xD800, hi: 0xDFFF}}); len(got) != 0 {
		t.Fatalf("surrogate-only range should be empty, got %+v", got)
	}
}

func TestUTF8SequencesRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		set  runeSet
		pred func(rune) bool
	}{
		{
			name: "all_scalars",
			set:  runeSetFromRange(0, unicode.MaxRune),
			pred: func(r rune) bool { return true },
		},
		{
			name: "unicode_letter",
			set:  runeSetFromUnicodeTable(unicode.L),
			pred: unicode.IsLetter,
		},
		{
			name: "boundary_spans",
			set: normalizeRuneSet([]runeRange{
				{lo: 0x007E, hi: 0x0082},
				{lo: 0x07FE, hi: 0x0802},
				{lo: 0xD7FE, hi: 0xE002},
				{lo: 0xFFFE, hi: 0x10002},
			}),
			pred: func(r rune) bool {
				return (r >= 0x007E && r <= 0x0082) ||
					(r >= 0x07FE && r <= 0x0802) ||
					(r >= 0xD7FE && r <= 0xD7FF) ||
					(r >= 0xE000 && r <= 0xE002) ||
					(r >= 0xFFFE && r <= 0x10002)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seqs := utf8Sequences(tc.set)
			// Compile seqs into a small byte-DFA for O(len) lookup across all 1.1M scalars.
			b := &utf8NFABuilder{}
			frag := b.utf8SeqsFrag(seqs)
			b.states[frag.end].accept = true
			dfa, err := determinizeUTF8NFA(b.states, frag.start, maxAutomatonStates)
			if err != nil {
				t.Fatalf("determinizeUTF8NFA: %v", err)
			}
			matchBytes := func(in []byte) bool {
				st := int32(0)
				for _, c := range in {
					st = dfa.next[int(st)*automatonBytes+int(c)]
				}
				return dfa.accept[st]
			}

			var buf [utf8.UTFMax]byte
			for r := rune(0); r <= unicode.MaxRune; r++ {
				if r >= surrogateLo && r <= surrogateHi {
					continue
				}
				n := utf8.EncodeRune(buf[:], r)
				got := matchBytes(buf[:n])
				want := tc.pred(r)
				if got != want {
					t.Fatalf("rune U+%04X (%x): got %v, want %v", r, buf[:n], got, want)
				}
			}

			// Invalid UTF-8 bytes must never match any sequence.
			invalids := [][]byte{
				{0x80},
				{0xBF},
				{0xC0, 0x80},       // overlong NUL
				{0xC1, 0xBF},       // overlong
				{0xED, 0xA0, 0x80}, // U+D800 surrogate
				{0xED, 0xBF, 0xBF}, // U+DFFF surrogate
				{0xF4, 0x90, 0x80, 0x80},
				{0xFE},
				{0xFF},
			}
			for _, inv := range invalids {
				if matchBytes(inv) {
					t.Fatalf("invalid UTF-8 %x matched", inv)
				}
			}
		})
	}
}
