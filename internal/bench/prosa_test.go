package bench

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/internal/leanread"
)

// The output of Config(78, 4<<20) of Prosa's examples/bench/input.go at
// 5ed1d8e: its size and SHA-256, computed with Prosa. The input of the case
// prosa starts with it.
const (
	prosaConfigSize   = 4194197
	prosaConfigSHA256 = "6568da38da354db80c41131bfda567770f0f6f5790caf9b3c514933582dddf10"
)

// TestProsaInput checks the input of the case prosa: its size, its last
// boundary, that it is deterministic, and that it starts with the output of
// Prosa's generator followed by exactly one more line.
func TestProsaInput(t *testing.T) {
	c, ok := findCase("prosa")
	require.True(t, ok, `findCase("prosa") finds nothing`)
	in := input(t, c)
	const maxLine = 1 << 12
	assert.Falsef(t, len(in) < prosaBudget || len(in) > prosaBudget+maxLine, "prosa: %d bytes, want %d to %d", len(in), prosaBudget, prosaBudget+maxLine)
	assert.True(t, bytes.HasSuffix(in, []byte("\n")), "prosa: the input does not end with a line feed")

	again, err := prosaInput()
	require.NoError(t, err)
	assert.True(t, bytes.Equal(in, again), "prosa: two inputs differ")

	require.Greater(t, len(in), prosaConfigSize)
	sum := sha256.Sum256(in[:prosaConfigSize])
	assert.Equal(t, prosaConfigSHA256, hex.EncodeToString(sum[:]), "prosa: the input does not start with Config(78, 4<<20)")
	rest := in[prosaConfigSize:]
	assert.Falsef(t, bytes.IndexByte(rest, '\n') != len(rest)-1 && !bytes.HasPrefix(rest, []byte("\n[")), "prosa: %q is not one line", rest)
}

// TestProsaCase lexes the case prosa in each lane of the build with no
// unknown token, and checks that the lanes count the same tokens and that the
// input has every token type of the rule set.
func TestProsaCase(t *testing.T) {
	c, _ := findCase("prosa")
	in := input(t, c)
	lanes := []Lane{Control, Wrapped}
	if tagged() {
		lanes = []Lane{Instrumented}
	}
	var tokens uint64
	for _, l := range lanes {
		res, err := lex(c, l, in, nop, nop)
		require.NoErrorf(t, err, "prosa, %s: %v", l, err)
		assert.Falsef(t, res.Tokens == 0 || tokens != 0 && res.Tokens != tokens, "prosa, %s: %d tokens, want %d", l, res.Tokens, tokens)
		tokens = res.Tokens
		assert.Falsef(t, l == Instrumented && (res.Scanner.Unknown != 0 || res.Cursor.FillBytes != uint64(len(in))), "prosa: the counters %+v and %+v", res.Scanner, res.Cursor)
	}

	seen := map[bytescan.TokenType]bool{}
	sc := bytescan.NewWithCursor(c.newCursor(bytes.NewReader(in)))
	for _, r := range c.rules() {
		sc.MustAddRule(r.typ, r.rule)
	}
	for tok, err := sc.Next(); err == nil; tok, err = sc.Next() {
		seen[tok.Type()] = true
	}
	for _, r := range c.rules() {
		assert.Truef(t, seen[r.typ], "prosa: no token of type %s", r.typ)
	}
}

// TestProsaReadsTextCursor checks that the case prosa reads a text cursor,
// as docs/specs/measurement.md, "The case prosa", builds it, so its scanner
// cannot take the matcher path, which needs a byte cursor
// (docs/specs/production-mode.md). It asks the cursor for its mode with
// leanread.Reader.ByteMode, the predicate that the scanner uses to choose the
// path; a byte cursor fails it.
func TestProsaReadsTextCursor(t *testing.T) {
	c, _ := findCase("prosa")
	cur := c.newCursor(bytes.NewReader([]byte("[a]\n")))
	lr, ok := leanread.Of(cur)
	require.True(t, ok, "prosa: the cursor of the case has no read path")
	assert.False(t, lr.ByteMode(), "prosa: the case reads a byte cursor, want a text cursor")

	sc := bytescan.NewWithCursor(cur)
	for _, r := range c.rules() {
		sc.MustAddRule(r.typ, r.rule)
	}
	assert.False(t, matcher.InUse(sc), "the scanner of prosa uses a generated matcher")
}
