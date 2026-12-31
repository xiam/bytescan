package core_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/internal/tables"
	"github.com/xiam/bytescan/rules/core"
)

type scannedTok struct {
	typ   bytescan.TokenType
	start int
	end   int
	text  string
}

func scanAllText(t *testing.T, rules []matcher.Rule, input []byte, forceVM bool, wantInUse bool) []scannedTok {
	t.Helper()
	prev := matcher.UseVM(forceVM)
	defer matcher.UseVM(prev)

	sc := bytescan.NewWithCursor(cursor.NewReader(bytes.NewReader(input)))
	for _, r := range rules {
		require.NoError(t, sc.AddRule(r.Type, r.Rule))
	}
	assert.Equal(t, wantInUse, matcher.InUse(sc), "matcher.InUse mismatch")

	var out []scannedTok
	for {
		tok, err := sc.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		out = append(out, scannedTok{
			typ:   tok.Type(),
			start: tok.Span().Start().ByteOffset(),
			end:   tok.Span().End().ByteOffset(),
			text:  tok.Text(),
		})
	}
	return out
}

var utf8TestIter atomic.Uint64

func TestUTF8MatcherEqualTokensAllPaths(t *testing.T) {
	id := utf8TestIter.Add(1)
	// Rule set covering Latin-1, CJK, Greek, emoji, and unmatched scalars.
	rules := []matcher.Rule{
		{Type: bytescan.TokenType(fmt.Sprintf("WORD_%d", id)), Rule: core.RuneRun(core.UnicodeLetter)},
		{Type: bytescan.TokenType(fmt.Sprintf("NUMBER_%d", id)), Rule: core.Sequence(
			core.RuneRun(core.UnicodeNumber),
			core.Optional(core.Sequence(core.Literal("."), core.RuneRun(core.UnicodeNumber))),
		)},
		{Type: bytescan.TokenType(fmt.Sprintf("PUNCT_%d", id)), Rule: core.RuneRun(core.UnicodePunct)},
		{Type: bytescan.TokenType(fmt.Sprintf("SPACE_%d", id)), Rule: core.RuneRun(core.UnicodeSeparator.Or(core.ASCIISpace))},
	}

	// Input includes Latin-1 (é, ü), CJK (猫, 東京), Greek (Ω), fullwidth digits (１２３),
	// ideographic space (　), and unmatched symbols above U+007F (→, 😀) that no rule matches.
	input := []byte("é ü 東京123.45　猫，Ω→😀!")

	// 1. Registration absent: VM fallback on text cursor.
	vmAbsent := scanAllText(t, rules, input, false, false)

	// 2. Register UTF-8 matcher and verify generated path is in use.
	set := matcher.Set{Name: "utf8_parity", Rules: rules, UTF8: true}
	fp, encoded, err := set.Encode()
	require.NoError(t, err)
	matcher.Register(fp, encoded)

	genToks := scanAllText(t, rules, input, false, true)
	assert.Equal(t, vmAbsent, genToks, "generated UTF-8 matcher must match absent-registration VM")

	// 3. VM forced: same caller configuration with matcher.UseVM(true).
	vmForced := scanAllText(t, rules, input, true, false)
	assert.Equal(t, vmAbsent, vmForced, "forced VM must match absent-registration VM")

	// Verify unmatched multibyte scalars (→ and 😀) each produce a single UNKNOWN token
	// with their full UTF-8 byte span.
	var unknowns []scannedTok
	for _, tok := range genToks {
		if tok.typ == bytescan.TokenTypeUnknown {
			unknowns = append(unknowns, tok)
		}
	}
	require.Len(t, unknowns, 2)
	assert.Equal(t, "→", unknowns[0].text)
	assert.Equal(t, 3, unknowns[0].end-unknowns[0].start)
	assert.Equal(t, "😀", unknowns[1].text)
	assert.Equal(t, 4, unknowns[1].end-unknowns[1].start)
}

func TestUTF8MatcherMalformedInput(t *testing.T) {
	// Mix valid UTF-8 ("é"), actual encoded U+FFFD, invalid byte 0xFF, and genuinely
	// truncated 2-byte prefix 0xE2 0x82 before 'b'.
	input := []byte{'a', 0xFF, 0xC3, 0xA9, 0xE2, 0x82, 'b', 0xEF, 0xBF, 0xBD}

	cases := []struct {
		name  string
		rules []matcher.Rule
	}{
		{
			name:  "unicode_letter",
			rules: []matcher.Rule{{Type: "LETTER_MAL", Rule: core.Rune(core.UnicodeLetter)}},
		},
		{
			name:  "any_rune",
			rules: []matcher.Rule{{Type: "ANY_MAL", Rule: core.Rune(core.AnyRune)}},
		},
		{
			name:  "literal_replacement",
			rules: []matcher.Rule{{Type: "REPL_MAL", Rule: core.Literal("\ufffd")}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set := matcher.Set{Name: "utf8_malformed_" + tc.name, Rules: tc.rules, UTF8: true}
			fp, encoded, err := set.Encode()
			require.NoError(t, err)
			matcher.Register(fp, encoded)

			genToks := scanAllText(t, tc.rules, input, false, true)
			vmToks := scanAllText(t, tc.rules, input, true, false)
			assert.Equal(t, vmToks, genToks, "generated UTF-8 matcher must match text-cursor VM on malformed UTF-8")
		})
	}
}

func TestUTF8MatcherPerTokenLimitMultibyteScalar(t *testing.T) {
	id := utf8TestIter.Add(1)
	// Rules "a" and "ab" on input "a猫" with a 2-byte token attempt limit.
	rules := []matcher.Rule{
		{Type: bytescan.TokenType(fmt.Sprintf("A_%d", id)), Rule: core.Literal("a")},
		{Type: bytescan.TokenType(fmt.Sprintf("AB_%d", id)), Rule: core.Literal("ab")},
	}
	input := []byte("a猫")

	run := func(forceVM, wantInUse bool) (error, int) {
		prev := matcher.UseVM(forceVM)
		defer matcher.UseVM(prev)
		c := cursor.NewReader(bytes.NewReader(input))
		sc := bytescan.NewWithCursorOptions(c, bytescan.WithMaxTokenBytes(2))
		for _, r := range rules {
			require.NoError(t, sc.AddRule(r.Type, r.Rule))
		}
		assert.Equal(t, wantInUse, matcher.InUse(sc))
		_, err := sc.Next()
		return err, c.Pos().Offset()
	}

	// Absent registration (VM fallback).
	errAbsent, posAbsent := run(false, false)
	require.Error(t, errAbsent)
	assert.True(t, errors.Is(errAbsent, bytescan.ErrTokenTooLarge))
	assert.True(t, errors.Is(errAbsent, cursor.ErrRetentionExceeded))
	assert.Equal(t, 0, posAbsent)

	// Register UTF-8 matcher (generated path).
	set := matcher.Set{Name: "utf8_limit_a_ab", Rules: rules, UTF8: true}
	fp, encoded, err := set.Encode()
	require.NoError(t, err)
	matcher.Register(fp, encoded)

	errGen, posGen := run(false, true)
	require.Error(t, errGen)
	assert.True(t, errors.Is(errGen, bytescan.ErrTokenTooLarge))
	assert.True(t, errors.Is(errGen, cursor.ErrRetentionExceeded))
	assert.Equal(t, 0, posGen)

	// Forced VM.
	errForced, posForced := run(true, false)
	require.Error(t, errForced)
	assert.True(t, errors.Is(errForced, bytescan.ErrTokenTooLarge))
	assert.True(t, errors.Is(errForced, cursor.ErrRetentionExceeded))
	assert.Equal(t, 0, posForced)
}

func TestUTF8MatcherClassAboveLatin1Disambiguation(t *testing.T) {
	// Two classes that agree on every rune U+0000..U+00FF and differ above U+00FF.
	latin1OnlyLetter := core.Class(func(r rune) bool {
		return r <= 0xFF && unicode.IsLetter(r)
	})

	unicodeRules := []matcher.Rule{{Type: "L", Rule: core.Rune(core.UnicodeLetter)}}
	latin1Rules := []matcher.Rule{{Type: "L", Rule: core.Rune(latin1OnlyLetter)}}

	fpUnicode, encUnicode, err := (matcher.Set{Name: "unicode_letter_only", Rules: unicodeRules, UTF8: true}).Encode()
	require.NoError(t, err)
	fpLatin1, _, err := (matcher.Set{Name: "latin1_letter_only", Rules: latin1Rules, UTF8: true}).Encode()
	require.NoError(t, err)

	assert.NotEqual(t, fpUnicode, fpLatin1, "UTF-8 fingerprints must distinguish classes differing above U+00FF")

	// Register only the UnicodeLetter UTF-8 matcher.
	matcher.Register(fpUnicode, encUnicode)

	// Scanner with UnicodeLetter uses the generated matcher and matches '猫'.
	toksUni := scanAllText(t, unicodeRules, []byte("é猫"), false, true)
	require.Len(t, toksUni, 2)
	assert.Equal(t, bytescan.TokenType("L"), toksUni[0].typ)
	assert.Equal(t, bytescan.TokenType("L"), toksUni[1].typ)

	// Scanner with latin1OnlyLetter falls back to the VM and treats '猫' as UNKNOWN.
	toksLat := scanAllText(t, latin1Rules, []byte("é猫"), false, false)
	require.Len(t, toksLat, 2)
	assert.Equal(t, bytescan.TokenType("L"), toksLat[0].typ)
	assert.Equal(t, bytescan.TokenTypeUnknown, toksLat[1].typ)
}

func TestUTF8MatcherCJKTableSizeAndSetupCost(t *testing.T) {
	number := core.RuneRun(core.UnicodeNumber)
	fraction := core.Optional(core.Sequence(core.Literal("."), number))
	decimal := core.Sequence(number, fraction)
	cjkRules := []matcher.Rule{
		{Type: "WORD", Rule: core.RuneRun(core.UnicodeLetter)},
		{Type: "NUMBER", Rule: decimal},
		{Type: "PUNCT", Rule: core.RuneRun(core.UnicodePunct)},
		{Type: "SYMBOL", Rule: core.RuneRun(core.UnicodeSymbol)},
		{Type: "SPACE", Rule: core.RuneRun(core.UnicodeSeparator.Or(core.ASCIISpace))},
	}

	t0 := time.Now()
	set := matcher.Set{Name: "cjk_utf8", Rules: cjkRules, UTF8: true}
	fp, encoded, err := set.Encode()
	require.NoError(t, err)
	encodeDur := time.Since(t0)

	ver, ok := tables.Version(encoded)
	require.True(t, ok)
	tbl, err := tables.Decode(encoded, ver)
	require.NoError(t, err)
	t.Logf("cjk UTF-8 table: states=%d classes=%d encoded_bytes=%d encode_time=%v",
		len(tbl.Accept), tbl.Classes(), len(encoded), encodeDur)

	matcher.Register(fp, encoded)

	// Measure scanner setup cost (first lookup caches node parts; subsequent lookups reuse).
	prev := matcher.UseVM(false)
	defer matcher.UseVM(prev)
	t1 := time.Now()
	sc1 := bytescan.NewWithCursor(cursor.NewReader(strings.NewReader("東京　123.45。")))
	for _, r := range cjkRules {
		require.NoError(t, sc1.AddRule(r.Type, r.Rule))
	}
	require.True(t, matcher.InUse(sc1))
	setupCached := time.Since(t1)
	t.Logf("cjk UTF-8 scanner setup (cached node parts): %v", setupCached)
}

func TestUTF8MatcherEmptyClassLookaheadParity(t *testing.T) {
	id := utf8TestIter.Add(1)
	empty := core.AnyRune.Not()
	rulesLimit := []matcher.Rule{
		{
			Type: bytescan.TokenType(fmt.Sprintf("EMPTY_LIM_%d", id)),
			Rule: core.Choice(core.Literal("a"), core.Sequence(core.Literal("a"), core.Rune(empty))),
		},
	}
	setLim := matcher.Set{Name: "utf8_empty_lim", Rules: rulesLimit, UTF8: true}
	fpLim, encLim, err := setLim.Encode()
	require.NoError(t, err)
	matcher.Register(fpLim, encLim)

	runLimit := func(forceVM, wantInUse bool) (error, int) {
		prev := matcher.UseVM(forceVM)
		defer matcher.UseVM(prev)
		c := cursor.NewReader(strings.NewReader("ab"))
		sc := bytescan.NewWithCursorOptions(c, bytescan.WithMaxTokenBytes(1))
		for _, r := range rulesLimit {
			require.NoError(t, sc.AddRule(r.Type, r.Rule))
		}
		assert.Equal(t, wantInUse, matcher.InUse(sc))
		_, err := sc.Next()
		return err, c.Pos().Offset()
	}
	errGen, posGen := runLimit(false, true)
	errVM, posVM := runLimit(true, false)
	require.Error(t, errGen)
	require.Error(t, errVM)
	assert.True(t, errors.Is(errGen, bytescan.ErrTokenTooLarge))
	assert.True(t, errors.Is(errVM, bytescan.ErrTokenTooLarge))
	assert.Equal(t, posVM, posGen)

	rulesLA := []matcher.Rule{
		{
			Type: bytescan.TokenType(fmt.Sprintf("EMPTY_LA_%d", id)),
			Rule: core.Sequence(core.Literal("a"), core.Optional(core.Rune(empty))),
		},
	}
	setLA := matcher.Set{Name: "utf8_empty_la", Rules: rulesLA, UTF8: true}
	fpLA, encLA, err := setLA.Encode()
	require.NoError(t, err)
	matcher.Register(fpLA, encLA)

	runLA := func(forceVM, wantInUse bool) int {
		prev := matcher.UseVM(forceVM)
		defer matcher.UseVM(prev)
		sc := bytescan.NewWithCursor(cursor.NewReader(strings.NewReader("ab")))
		for _, r := range rulesLA {
			require.NoError(t, sc.AddRule(r.Type, r.Rule))
		}
		assert.Equal(t, wantInUse, matcher.InUse(sc))
		_, la, err := sc.NextLookahead()
		require.NoError(t, err)
		return la.After
	}
	assert.Equal(t, runLA(true, false), runLA(false, true), "NextLookahead.After must match VM for empty class")
}

func TestUTF8MatcherCountedRunBudget(t *testing.T) {
	// Moderate counted run succeeds promptly.
	mod := matcher.Set{
		Name:  "utf8_counted_512",
		Rules: []matcher.Rule{{Type: "L", Rule: core.RuneRunMax(core.ASCIILetter, 512)}},
		UTF8:  true,
	}
	_, _, err := mod.Encode()
	require.NoError(t, err)

	// Oversized counted run refuses promptly before allocating proportionally.
	over := matcher.Set{
		Name:  "utf8_counted_4096",
		Rules: []matcher.Rule{{Type: "L", Rule: core.RuneRunMax(core.ASCIILetter, 4096)}},
		UTF8:  true,
	}
	_, _, err = over.Encode()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "budget")
}
