package lean_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/exp/lean"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/rules/core"
)

func registerSet(t *testing.T, name string, rules []lean.Rule) {
	t.Helper()
	fp, tables, err := (matcher.Set{Name: name, Rules: rules}).Encode()
	require.NoError(t, err)
	matcher.Register(fp, tables)
}

func sampleRules() []lean.Rule {
	space := core.RuneSet(" \t\r\n")
	letter := core.RuneRange('a', 'z').Or(core.RuneRange('A', 'Z'))
	digit := core.RuneRange('0', '9')
	alnum := letter.Or(digit)
	return []lean.Rule{
		{Type: "WS", Rule: core.RuneRun(space)},
		{Type: "IDENT", Rule: core.Sequence(core.Rune(letter), core.ZeroOrMore(core.Rune(alnum)))},
		{Type: "NUM", Rule: core.RuneRun(digit)},
		{Type: "EQ", Rule: core.Literal("=")},
	}
}

func TestZeroAllocsGenerated(t *testing.T) {
	rules := sampleRules()
	registerSet(t, "lean_zero_allocs", rules)

	prev := matcher.UseVM(false)
	defer matcher.UseVM(prev)

	rs := lean.MustRuleSet(rules)
	require.True(t, rs.UsesMatcher(), "expected generated matcher to be selected")

	in1 := []byte("alpha = 123\nbeta = 456\n")
	in2 := []byte("gamma = 789\n")
	sc := lean.New(nil)

	// Measure Reset + first token + every later token together so setup cannot
	// move from one call to the next.
	allocs := testing.AllocsPerRun(100, func() {
		sc.Reset(in1)
		for {
			_, err := sc.Next(rs)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		}
		sc.Reset(in2)
		for {
			_, err := sc.Next(rs)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		}
	})
	assert.Equal(t, float64(0), allocs, "expected 0 allocations on generated backend")
}

func TestPosSetPosAndReset(t *testing.T) {
	rules := sampleRules()
	registerSet(t, "lean_pos_reset", rules)

	rs := lean.MustRuleSet(rules)
	sc := lean.New([]byte("foo 42"))

	assert.Equal(t, 0, sc.Pos())
	tok, err := sc.Next(rs)
	require.NoError(t, err)
	assert.Equal(t, lean.Token{Type: "IDENT", Off: 0, Len: 3, After: 1}, tok)
	assert.Equal(t, 3, sc.Pos())

	// Out-of-range offsets return ErrInvalidOffset and change nothing.
	err = sc.SetPos(-1)
	require.ErrorIs(t, err, lean.ErrInvalidOffset)
	assert.Equal(t, 3, sc.Pos())

	err = sc.SetPos(7)
	require.ErrorIs(t, err, lean.ErrInvalidOffset)
	assert.Equal(t, 3, sc.Pos())

	// Valid rewind and re-scan.
	require.NoError(t, sc.SetPos(0))
	assert.Equal(t, 0, sc.Pos())
	tok2, err := sc.Next(rs)
	require.NoError(t, err)
	assert.Equal(t, tok, tok2)

	// Setting to len(in) yields io.EOF.
	require.NoError(t, sc.SetPos(6))
	_, err = sc.Next(rs)
	assert.Equal(t, io.EOF, err)

	// Reset to new text.
	sc.Reset([]byte("99"))
	assert.Equal(t, 0, sc.Pos())
	tok3, err := sc.Next(rs)
	require.NoError(t, err)
	assert.Equal(t, lean.Token{Type: "NUM", Off: 0, Len: 2, After: 0}, tok3)
}

func TestMaxTokenBytesBothBackends(t *testing.T) {
	// A short winning match ("a") whose longer candidate ("aaaaa") carries
	// speculative lookahead over the budget.
	rules := []lean.Rule{
		{Type: "SHORT", Rule: core.Literal("a")},
		{Type: "LONG", Rule: core.Literal("aaaaa")},
		{Type: "B", Rule: core.Literal("b")},
	}
	registerSet(t, "lean_budget_lookahead", rules)

	for _, forceVM := range []bool{false, true} {
		name := "generated"
		if forceVM {
			name = "vm"
		}
		t.Run(name, func(t *testing.T) {
			prev := matcher.UseVM(forceVM)
			defer matcher.UseVM(prev)

			rs := lean.MustRuleSet(rules)
			assert.Equal(t, !forceVM, rs.UsesMatcher())

			// 1. Short winning match whose longer candidate takes the attempt
			// over budget: input "b" + "aaaab". Starting at offset 1 ("aaaab"),
			// budget 3: reads 'a'(1), 'a'(2), 'a'(3) — LONG is still alive, so
			// reading 4th 'a' exceeds budget 3 even though SHORT ("a") already
			// matched at length 1.
			in := []byte("baaaab")

			// Verify reference bytescan.Scanner behavior on the same input.
			refCur := cursor.NewByteReader(bytes.NewReader(in))
			refSc := bytescan.NewWithCursorOptions(
				refCur,
				bytescan.WithMaxTokenBytes(3),
			)
			for _, r := range rules {
				refSc.MustAddRule(r.Type, r.Rule)
			}
			tokB, err := refSc.Next()
			require.NoError(t, err)
			assert.Equal(t, bytescan.TokenType("B"), tokB.Type())
			refOffsetBeforeFail := refCur.Pos().Offset()
			_, refErr := refSc.Next()
			require.Error(t, refErr)
			assert.True(t, errors.Is(refErr, bytescan.ErrTokenTooLarge))
			assert.True(t, errors.Is(refErr, cursor.ErrRetentionExceeded))
			assert.Equal(t, refOffsetBeforeFail, refCur.Pos().Offset())

			// Now verify lean.Scanner matches reference semantics.
			sc := lean.New(in, lean.WithMaxTokenBytes(3))
			ltok, err := sc.Next(rs)
			require.NoError(t, err)
			assert.Equal(t, lean.Token{Type: "B", Off: 0, Len: 1, After: 0}, ltok)
			assert.Equal(t, refOffsetBeforeFail, sc.Pos())

			_, err = sc.Next(rs)
			require.Error(t, err)
			assert.True(t, errors.Is(err, bytescan.ErrTokenTooLarge), "err=%v", err)
			assert.True(t, errors.Is(err, cursor.ErrRetentionExceeded), "err=%v", err)
			assert.Equal(t, refOffsetBeforeFail, sc.Pos(), "position must remain unchanged on budget error")

			// 2. Attempt that fits the budget exactly: "aaab" with budget 4
			// examines 'a'(1), 'a'(2), 'a'(3), 'b'(4) -> dead, returns SHORT "a"
			// with After=3 (total examined = 4 == budget).
			exactIn := []byte("aaab")
			scExact := lean.New(exactIn, lean.WithMaxTokenBytes(4))
			tok, err := scExact.Next(rs)
			require.NoError(t, err)
			assert.Equal(t, lean.Token{Type: "SHORT", Off: 0, Len: 1, After: 3}, tok)
			assert.Equal(t, 1, scExact.Pos())
		})
	}
}

func TestVMFallbackParity(t *testing.T) {
	space := core.RuneSet(" \t\r\n")
	letter := core.RuneRange('a', 'z').Or(core.RuneRange('A', 'Z'))
	digit := core.RuneRange('0', '9')
	alnum := letter.Or(digit)
	rules := []lean.Rule{
		{Type: "WS", Rule: core.RuneRun(space)},
		{Type: "KW", Rule: core.Literal("if")},
		{Type: "IDENT", Rule: core.Sequence(core.Rune(letter), core.ZeroOrMore(core.Rune(alnum)))},
		{Type: "NUM", Rule: core.RuneRun(digit)},
		{Type: bytescan.TokenTypeUnknown, Rule: core.Literal("??")},
	}
	registerSet(t, "lean_vm_parity", rules)

	in := []byte("if iff 123 ?? ! end")

	prev := matcher.UseVM(false)
	rsGen := lean.MustRuleSet(rules)
	require.True(t, rsGen.UsesMatcher())

	matcher.UseVM(true)
	rsVM := lean.MustRuleSet(rules)
	require.False(t, rsVM.UsesMatcher())
	matcher.UseVM(prev)

	genToks := collectAll(t, lean.New(in), rsGen)
	vmToks := collectAll(t, lean.New(in), rsVM)
	assert.Equal(t, vmToks, genToks)

	// Also compare against bytescan.Scanner on a byte cursor.
	refSc := bytescan.NewWithCursor(cursor.NewByteReader(bytes.NewReader(in)))
	for _, r := range rules {
		refSc.MustAddRule(r.Type, r.Rule)
	}
	var refToks []lean.Token
	for {
		tok, la, err := refSc.NextLookahead()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		refToks = append(refToks, lean.Token{
			Type:  tok.Type(),
			Off:   tok.Span().Start().ByteOffset(),
			Len:   tok.Span().End().ByteOffset() - tok.Span().Start().ByteOffset(),
			After: la.After,
		})
	}
	assert.Equal(t, refToks, genToks)
}

func TestVMFallbackSourcePositionFlags(t *testing.T) {
	// Rules sensitive to BOF and BOL flags.
	bofB := func(sym bytescan.Symbol) (bytescan.Rule, bytescan.State) {
		if sym.IsBOF() && sym.Rune() == 'b' {
			return nil, bytescan.StateAccept
		}
		return nil, bytescan.StateReject
	}
	bolB := func(sym bytescan.Symbol) (bytescan.Rule, bytescan.State) {
		if sym.IsBOL() && sym.Rune() == 'b' {
			return nil, bytescan.StateAccept
		}
		return nil, bytescan.StateReject
	}

	rules1 := []lean.Rule{
		{Type: "BOF_B", Rule: bofB},
		{Type: "BOL_B", Rule: bolB},
		{Type: "A", Rule: core.Literal("a")},
		{Type: "B", Rule: core.Literal("b")},
		{Type: "NL", Rule: core.Literal("\n")},
	}
	rules2 := []lean.Rule{
		{Type: "BOF_B", Rule: bofB},
		{Type: "BOL_B", Rule: bolB},
		{Type: "B", Rule: core.Literal("b")},
		{Type: "NL", Rule: core.Literal("\n")},
	}

	rs1 := lean.MustRuleSet(rules1)
	rs2 := lean.MustRuleSet(rules2)
	require.False(t, rs1.UsesMatcher())
	require.False(t, rs2.UsesMatcher())

	in := []byte("ab\nb")

	// 1. SetPos rebuilds: mid-line (offset 1 -> plain B, neither BOF nor BOL)
	// and after newline (offset 3 -> BOL_B, BOL but not BOF).
	sc := lean.New(in)
	require.NoError(t, sc.SetPos(1))
	tok, err := sc.Next(rs1)
	require.NoError(t, err)
	assert.Equal(t, lean.Token{Type: "B", Off: 1, Len: 1, After: 0}, tok)

	require.NoError(t, sc.SetPos(3))
	tok, err = sc.Next(rs1)
	require.NoError(t, err)
	assert.Equal(t, lean.Token{Type: "BOL_B", Off: 3, Len: 1, After: 0}, tok)

	// 2. Rule-set switch rebuilds: offset 0 -> A (rs1), offset 1 -> B (rs2,
	// mid-line), offset 2 -> NL (rs1), offset 3 -> BOL_B (rs2, after newline).
	sc.Reset(in)
	tok, err = sc.Next(rs1)
	require.NoError(t, err)
	assert.Equal(t, lean.Token{Type: "A", Off: 0, Len: 1, After: 0}, tok)

	tok, err = sc.Next(rs2)
	require.NoError(t, err)
	assert.Equal(t, lean.Token{Type: "B", Off: 1, Len: 1, After: 0}, tok)

	tok, err = sc.Next(rs1)
	require.NoError(t, err)
	assert.Equal(t, lean.Token{Type: "NL", Off: 2, Len: 1, After: 0}, tok)

	tok, err = sc.Next(rs2)
	require.NoError(t, err)
	assert.Equal(t, lean.Token{Type: "BOL_B", Off: 3, Len: 1, After: 0}, tok)
}

func TestLineCol(t *testing.T) {
	in := []byte("ab\ncd\r\nef\rgh")
	sc := lean.New(in)

	// Compare every valid offset [0, len(in)] against cursor.NewByteReader.
	cur := cursor.NewByteReader(bytes.NewReader(in))
	for off := 0; off <= len(in); off++ {
		line, col, err := sc.LineCol(off)
		require.NoError(t, err)
		assert.Equal(t, cur.Pos().Line(), line, "line at offset %d", off)
		assert.Equal(t, cur.Pos().Column(), col, "col at offset %d", off)
		if off < len(in) {
			_, _, err := cur.ReadRune()
			require.NoError(t, err)
		}
	}

	_, _, err := sc.LineCol(-1)
	assert.ErrorIs(t, err, lean.ErrInvalidOffset)
	_, _, err = sc.LineCol(len(in) + 1)
	assert.ErrorIs(t, err, lean.ErrInvalidOffset)
}

func TestRuleSetValidation(t *testing.T) {
	_, err := lean.NewRuleSet(nil)
	assert.ErrorIs(t, err, bytescan.ErrNoRules)

	_, err = lean.NewRuleSet([]lean.Rule{{Type: "", Rule: core.Literal("a")}})
	assert.ErrorIs(t, err, bytescan.ErrEmptyRuleType)

	_, err = lean.NewRuleSet([]lean.Rule{{Type: "A", Rule: nil}})
	assert.ErrorIs(t, err, bytescan.ErrNilRule)

	_, err = lean.NewRuleSet([]lean.Rule{
		{Type: "A", Rule: core.Literal("a")},
		{Type: "A", Rule: core.Literal("b")},
	})
	assert.ErrorIs(t, err, bytescan.ErrDuplicateRule)
}

func collectAll(t *testing.T, sc *lean.Scanner, rs *lean.RuleSet) []lean.Token {
	t.Helper()
	var out []lean.Token
	for {
		tok, err := sc.Next(rs)
		if err == io.EOF {
			return out
		}
		require.NoError(t, err)
		out = append(out, tok)
	}
}
