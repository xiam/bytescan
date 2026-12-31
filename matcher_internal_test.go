package bytescan

import (
	"encoding/hex"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/internal/fingerprint"
	"github.com/xiam/bytescan/internal/tables"
)

// These tests cover the registry of generated matchers and the step of a
// matcher in the rules processor, with matchers written by hand. The tests of
// package rules/core register the matchers that the generator builds and
// compare the matcher path with the VM through the scanner.

// abTables returns the tables of the rule set {A: "a", AB: "ab"} over bytes.
// State 0 is the start; 1 has read "a"; 2 has read "ab"; 3 is dead.
func abTables() *tables.Tables {
	t := &tables.Tables{
		// Class 0 is every other byte, class 1 is 'a', class 2 is 'b'.
		Next: []int32{
			3, 1, 3, // 0
			3, 3, 2, // 1
			3, 3, 3, // 2
			3, 3, 3, // 3
		},
		Accept: []int32{-1, 0, 1, -1},
		Alive:  []bool{true, true, false, false},
	}
	t.Class['a'] = 1
	t.Class['b'] = 2
	return t
}

// abEncoded returns the encoding of abTables in the format that rules/core
// registered. The test binary links rules/core through the external tests of
// this package.
func abEncoded(t *testing.T) string {
	t.Helper()
	version, ok := fingerprint.Format()
	require.True(t, ok, "rules/core registered no format version")
	return tables.Encode(version, abTables())
}

// testSum returns a fingerprint that no rule set of the tests has, made of
// the byte b.
func testSum(b byte) (fingerprint.Sum, string) {
	var sum fingerprint.Sum
	for i := range sum {
		sum[i] = b
	}
	return sum, hex.EncodeToString(sum[:])
}

// registerPanic returns the panic of registerMatcher, or "" when it returns.
func registerPanic(fp, blob string) (msg string) {
	defer func() { msg, _ = recover().(string) }()
	registerMatcher(fp, blob)
	return ""
}

func TestRegisterMatcherRefuses(t *testing.T) {
	sum, good := testSum(0xe1)
	blob := abEncoded(t)
	tests := []struct {
		name        string
		fingerprint string
		tables      string
		want        string
	}{
		{name: "short fingerprint", fingerprint: good[:62], tables: blob, want: "has 62 characters, want 64"},
		{name: "uppercase fingerprint", fingerprint: strings.ToUpper(good), tables: blob, want: "is not lowercase"},
		{name: "not hexadecimal", fingerprint: "zz" + good[2:], tables: blob, want: "invalid byte"},
		{name: "empty tables", fingerprint: good, tables: "", want: "no format version"},
		{name: "truncated tables", fingerprint: good, tables: blob[:len(blob)-1], want: "end too early"},
		{name: "a byte after the tables", fingerprint: good, tables: blob + "\x00", want: "after their end"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := registerPanic(tt.fingerprint, tt.tables)
			assert.Containsf(t, msg, tt.want, "the panic of registerMatcher")
			assert.Truef(t, strings.HasPrefix(msg, "bytescan: matcher.Register"), "the panic %q names matcher.Register", msg)
		})
	}
	assert.Nil(t, registeredMatcher(sum, 2), "refused tables are registered")
}

// TestRegisterMatcherOtherFormat checks that tables in another format are
// ignored, without a panic, even when the rest of them would not decode.
func TestRegisterMatcherOtherFormat(t *testing.T) {
	version, ok := fingerprint.Format()
	require.True(t, ok)
	sum, fp := testSum(0xe5)

	other := tables.Encode(version+1, abTables())
	assert.Empty(t, registerPanic(fp, other))
	assert.Empty(t, registerPanic(fp, other[:len(other)-3]), "truncated tables of another format")
	assert.Nil(t, registeredMatcher(sum, 2), "tables of another format are registered")

	registerMatcher(fp, abEncoded(t))
	assert.NotNil(t, registeredMatcher(sum, 2), "the current format after another")
}

// TestRegisterMatcherKeepsFirst checks that the registry keeps the first
// matcher of a fingerprint.
func TestRegisterMatcherKeepsFirst(t *testing.T) {
	sum, fp := testSum(0xe2)
	version, _ := fingerprint.Format()
	registerMatcher(fp, abEncoded(t))

	other := abTables()
	other.Accept[1] = -1
	registerMatcher(fp, tables.Encode(version, other))

	m := registeredMatcher(sum, 2)
	require.NotNil(t, m)
	assert.Equal(t, int32(1), m.step(0, 'a'))
	assert.Equal(t, int32(0), m.accept[1], "a second registration replaced the first")
	assert.Equal(t, 3, m.classes)
	assert.Equal(t, int32(1), m.maxRule)
}

// TestRegisteredMatcherRuleCount checks that a matcher that names a rule
// beyond the rule set is not used.
func TestRegisteredMatcherRuleCount(t *testing.T) {
	sum, fp := testSum(0xe3)
	registerMatcher(fp, abEncoded(t))

	assert.Nil(t, registeredMatcher(sum, 1), "a matcher of rule 1 on a set of one rule")
	assert.NotNil(t, registeredMatcher(sum, 2))

	other, _ := testSum(0xe4)
	assert.Nil(t, registeredMatcher(other, 2), "a fingerprint with no matcher")
}

// matcherProcessor returns a rules processor of the set {A, ab} that steps the
// matcher of abTables, where ab is the type of the second rule. Its rules are
// never called.
func matcherProcessor(t *testing.T, ab TokenType) *rulesProcessor {
	t.Helper()
	never := func(Symbol) (Rule, State) {
		t.Fatal("the matcher path called a rule")
		return nil, StateReject
	}
	rp := newRulesProcessor([]TokenType{"A", ab}, map[TokenType]Rule{"A": never, ab: never})
	m, _, err := decodeMatcher(abEncoded(t))
	require.NoError(t, err)
	require.NotNil(t, m)
	rp.matcher = m
	rp.Reset()
	return rp
}

// TestProcessMatcher checks the decisions of the matcher step: the longest
// match, a decision at the first state where no rule reads on, at the EOF
// symbol and at a symbol out of the byte range, and the unknown token.
func TestProcessMatcher(t *testing.T) {
	eof := NewSymbol(RuneEOF, FlagEOF)
	tests := []struct {
		name    string
		symbols []Symbol
		typ     TokenType
		length  int

		// unknownAB names the rule AB TokenTypeUnknown.
		unknownAB bool
	}{
		{name: "longest match", symbols: []Symbol{NewSymbol('a', 0), NewSymbol('b', 0)}, typ: "AB", length: 2},
		{name: "shorter match at a dead state", symbols: []Symbol{NewSymbol('a', 0), NewSymbol('a', 0)}, typ: "A", length: 1},
		{name: "match at the EOF symbol", symbols: []Symbol{NewSymbol('a', 0), eof}, typ: "A", length: 1},
		{name: "no match", symbols: []Symbol{NewSymbol('x', 0)}, typ: TokenTypeUnknown, length: 1},
		{name: "EOF symbol first", symbols: []Symbol{eof}, typ: TokenTypeUnknown, length: 1},
		{name: "a match of a rule of type UNKNOWN", unknownAB: true, symbols: []Symbol{NewSymbol('a', 0), NewSymbol('b', 0)}, typ: TokenTypeUnknown, length: 1},
		{name: "a symbol above U+00FF", symbols: []Symbol{NewSymbol('a', 0), NewSymbol(0x161, 0)}, typ: "A", length: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ab := TokenType("AB")
			if tt.unknownAB {
				ab = TokenTypeUnknown
			}
			rp := matcherProcessor(t, ab)
			last := len(tt.symbols) - 1
			for i, s := range tt.symbols {
				typ, n := rp.Process(s)
				if i < last {
					require.Equalf(t, -1, n, "symbol %d decided the token", i)
					continue
				}
				assert.Equal(t, tt.typ, typ)
				assert.Equal(t, tt.length, n)
			}
			assert.Equal(t, len(tt.symbols), rp.Len(), "the stack holds every symbol")

			rp.Reset()
			assert.Equal(t, 0, rp.Len())
			assert.Equal(t, int32(-1), rp.matchRule, "Reset leaves a match")
		})
	}
}

// emptyRegistry empties the registry of matchers until the end of the test,
// as in a program with no generated code, and lifts the switch that forces
// the VM.
func emptyRegistry(t *testing.T) {
	t.Helper()
	matchersMu.Lock()
	saved, savedAny := matchers, anyMatcher.Load()
	matchers = map[fingerprint.Sum]*matcher{}
	anyMatcher.Store(false)
	matchersMu.Unlock()
	was := useVM(false)

	t.Cleanup(func() {
		useVM(was)
		matchersMu.Lock()
		matchers = saved
		anyMatcher.Store(savedAny)
		matchersMu.Unlock()
	})
}

// countFingerprints counts the fingerprints that scanners compute until the end
// of the test. Every fingerprint is of no set, so no matcher is found.
func countFingerprints(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	previous := fingerprint.Register(func([]fingerprint.Rule) (fingerprint.Sum, bool) {
		n.Add(1)
		return fingerprint.Sum{}, false
	})
	t.Cleanup(func() { fingerprint.Register(previous) })
	return &n
}

// byteScanner returns a scanner of one rule on a byte cursor over "ab".
func byteScanner() *Scanner {
	sc := NewWithCursor(cursor.NewByteReader(strings.NewReader("ab")))
	sc.MustAddRule("A", func(s Symbol) (Rule, State) {
		if s.Rune() == 'a' {
			return nil, StateAccept
		}
		return nil, StateReject
	})
	return sc
}

// TestChooseMatcherEmptyRegistry checks that a scanner on a byte cursor
// computes no fingerprint, and allocates nothing to choose its path, while no
// matcher is registered; and that it computes one once a matcher is.
func TestChooseMatcherEmptyRegistry(t *testing.T) {
	emptyRegistry(t)
	fingerprints := countFingerprints(t)

	sc := byteScanner()
	assert.False(t, sc.usesMatcher())
	assert.Equal(t, int32(0), fingerprints.Load(), "a fingerprint with no matcher registered")
	allocs := testing.AllocsPerRun(100, func() { _, _ = sc.chooseMatcher() })
	assert.Zero(t, allocs, "the choice of the path allocates with no matcher registered")

	_, fp := testSum(0xe6)
	registerMatcher(fp, abEncoded(t))
	assert.False(t, byteScanner().usesMatcher())
	assert.Equal(t, int32(1), fingerprints.Load(), "no fingerprint with a matcher registered")
}
