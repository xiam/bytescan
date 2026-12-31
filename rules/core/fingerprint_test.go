package core_test

import (
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/internal/fingerprint"
	"github.com/xiam/bytescan/rules/core"
)

// fpRule is one rule of a rule set in the tests of the fingerprint.
type fpRule struct {
	typ  string
	rule bytescan.Rule
}

// sumOf returns the fingerprint of the rule set rs through the bridge, as a
// scanner asks for it.
func sumOf(rs ...fpRule) (fingerprint.Sum, bool) {
	rules := make([]fingerprint.Rule, len(rs))
	for i, r := range rs {
		rules[i] = fingerprint.Rule{Type: r.typ, Start: r.rule}
	}
	return fingerprint.Of(rules)
}

// mustSum returns the fingerprint of rs and fails the test when it has none.
func mustSum(t *testing.T, rs ...fpRule) fingerprint.Sum {
	t.Helper()
	sum, ok := sumOf(rs...)
	require.True(t, ok, "the rule set has no fingerprint")
	return sum
}

// fpSet builds a small rule set of pure core rules, a new value each call.
func fpSet() []fpRule {
	word := core.Rune(core.ASCIILetter.Or(core.RuneSet("_")))
	return []fpRule{
		{"IF", core.Literal("if")},
		{"PLUS", core.Literal("+")},
		{"IDENT", core.Sequence(word, core.ZeroOrMore(core.Rune(core.ASCIIWord)))},
		{"NUMBER", core.Sequence(core.Optional(core.Literal("-")), core.RuneRun(core.ASCIIDigit))},
		{"HEX", core.Sequence(core.LiteralIgnoreCase("0x"), core.Repeat(core.Rune(core.ASCIIHexDigit), 1, 8))},
		{"OP", core.Choice(core.AnyLiteral("==", "!=", "<="), core.AnyLiteralIgnoreCase("and", "or"))},
		{"SPACE", core.RuneRunMax(core.ASCIISpace, 64)},
		{"LETTERS", core.OneOrMore(core.Rune(core.UnicodeLetter))},
	}
}

func TestFingerprintSameSetTwice(t *testing.T) {
	assert.Equal(t, mustSum(t, fpSet()...), mustSum(t, fpSet()...))
}

func TestFingerprintSharedRuleValue(t *testing.T) {
	// A rule value used twice gives the part of a rule built twice.
	lit := core.Literal("ab")
	assert.Equal(t,
		mustSum(t, fpRule{"A", lit}, fpRule{"B", lit}),
		mustSum(t, fpRule{"A", core.Literal("ab")}, fpRule{"B", core.Literal("ab")}))
}

// TestFingerprintChanges changes the rule set of fpSet in each way that can
// change a token, and checks that each change gives another fingerprint.
func TestFingerprintChanges(t *testing.T) {
	base := mustSum(t, fpSet()...)
	changes := []struct {
		name   string
		change func(rs []fpRule) []fpRule
	}{
		{"a literal", func(rs []fpRule) []fpRule {
			rs[0].rule = core.Literal("iff")
			return rs
		}},
		{"a literal of one rune", func(rs []fpRule) []fpRule {
			rs[1].rule = core.Literal("-")
			return rs
		}},
		{"a combinator", func(rs []fpRule) []fpRule {
			word := core.Rune(core.ASCIILetter.Or(core.RuneSet("_")))
			rs[2].rule = core.Choice(word, core.ZeroOrMore(core.Rune(core.ASCIIWord)))
			return rs
		}},
		{"the order of the parts", func(rs []fpRule) []fpRule {
			word := core.Rune(core.ASCIILetter.Or(core.RuneSet("_")))
			rs[2].rule = core.Sequence(core.ZeroOrMore(core.Rune(core.ASCIIWord)), word)
			return rs
		}},
		{"one more part", func(rs []fpRule) []fpRule {
			sign := core.Optional(core.Literal("-"))
			digits := core.OneOrMore(core.Rune(core.ASCIIDigit))
			trailingSign := core.Optional(core.Literal("-"))
			rs[3].rule = core.Sequence(sign, digits, trailingSign)
			return rs
		}},
		{"a class", func(rs []fpRule) []fpRule {
			rs[3].rule = core.Sequence(core.Optional(core.Literal("-")), core.RuneRun(core.ASCIIOctalDigit))
			return rs
		}},
		{"the minimum of a count", func(rs []fpRule) []fpRule {
			rs[4].rule = core.Sequence(core.LiteralIgnoreCase("0x"), core.Repeat(core.Rune(core.ASCIIHexDigit), 2, 8))
			return rs
		}},
		{"the maximum of a count", func(rs []fpRule) []fpRule {
			rs[4].rule = core.Sequence(core.LiteralIgnoreCase("0x"), core.Repeat(core.Rune(core.ASCIIHexDigit), 1, 9))
			return rs
		}},
		{"no maximum of a count", func(rs []fpRule) []fpRule {
			rs[4].rule = core.Sequence(core.LiteralIgnoreCase("0x"), core.Repeat(core.Rune(core.ASCIIHexDigit), 1, -1))
			return rs
		}},
		{"the case of a literal", func(rs []fpRule) []fpRule {
			rs[4].rule = core.Sequence(core.Literal("0x"), core.Repeat(core.Rune(core.ASCIIHexDigit), 1, 8))
			return rs
		}},
		{"a literal that ignores case", func(rs []fpRule) []fpRule {
			rs[4].rule = core.Sequence(core.LiteralIgnoreCase("0b"), core.Repeat(core.Rune(core.ASCIIHexDigit), 1, 8))
			return rs
		}},
		{"a literal of a set", func(rs []fpRule) []fpRule {
			rs[5].rule = core.Choice(core.AnyLiteral("==", "!=", "<", "<="), core.AnyLiteralIgnoreCase("and", "or"))
			return rs
		}},
		{"a literal of a set that ignores case", func(rs []fpRule) []fpRule {
			rs[5].rule = core.Choice(core.AnyLiteral("==", "!=", "<="), core.AnyLiteralIgnoreCase("and", "xor"))
			return rs
		}},
		{"a set that ignores case for one that does not", func(rs []fpRule) []fpRule {
			rs[5].rule = core.Choice(core.AnyLiteral("==", "!=", "<="), core.AnyLiteral("and", "or"))
			return rs
		}},
		{"the bound of a run", func(rs []fpRule) []fpRule {
			rs[6].rule = core.RuneRunMax(core.ASCIISpace, 65)
			return rs
		}},
		{"a Unicode class", func(rs []fpRule) []fpRule {
			rs[7].rule = core.OneOrMore(core.Rune(core.UnicodeLetter.Or(core.UnicodeNumber)))
			return rs
		}},
		{"a token type", func(rs []fpRule) []fpRule {
			rs[1].typ = "PLUS_SIGN"
			return rs
		}},
		{"the order of the rules", func(rs []fpRule) []fpRule {
			rs[0], rs[2] = rs[2], rs[0]
			return rs
		}},
		{"one rule fewer", func(rs []fpRule) []fpRule {
			return rs[:len(rs)-1]
		}},
		{"one rule more", func(rs []fpRule) []fpRule {
			return append(rs, fpRule{"DOT", core.Literal(".")})
		}},
	}
	seen := map[fingerprint.Sum]string{base: "the base set"}
	for _, c := range changes {
		t.Run(c.name, func(t *testing.T) {
			sum := mustSum(t, c.change(fpSet())...)
			assert.NotEqual(t, base, sum)
			if other, ok := seen[sum]; ok {
				assert.Failf(t, "two changes share a fingerprint", "%s and %s", c.name, other)
			}
			seen[sum] = c.name
		})
	}
}

// TestFingerprintRuleBuiltAnotherWay shows that the fingerprint describes how
// a rule is built: RuneRun(c) is OneOrMore(Rune(c)), and two orders of the
// literals of one AnyLiteral are one trie.
func TestFingerprintRuleBuiltAnotherWay(t *testing.T) {
	assert.Equal(t,
		mustSum(t, fpRule{"N", core.RuneRun(core.ASCIIDigit)}),
		mustSum(t, fpRule{"N", core.OneOrMore(core.Rune(core.ASCIIDigit))}))
	assert.Equal(t,
		mustSum(t, fpRule{"OP", core.AnyLiteral("<", "<=", "<<")}),
		mustSum(t, fpRule{"OP", core.AnyLiteral("<<", "<=", "<")}))
}

func TestFingerprintHandWrittenRule(t *testing.T) {
	calls := 0
	hand := func(s bytescan.Symbol) (bytescan.Rule, bytescan.State) {
		calls++
		return nil, bytescan.StateReject
	}
	sets := map[string][]fpRule{
		"registered":          {{"A", core.Literal("a")}, {"HAND", hand}},
		"a part of a rule":    {{"A", core.Sequence(core.Literal("a"), hand)}},
		"an optional part":    {{"A", core.Optional(hand)}},
		"a part of a choice":  {{"A", core.Choice(core.Literal("a"), core.OneOrMore(hand))}},
		"a counted part":      {{"A", core.Repeat(hand, 1, 3)}},
		"at the line start":   {{"A", core.AtLineStart(core.Literal("a"))}},
		"a part at the start": {{"A", core.Sequence(core.AtLineStart(core.Literal("a")), core.Literal("b"))}},
	}
	for name, rs := range sets {
		t.Run(name, func(t *testing.T) {
			before := calls
			_, ok := sumOf(rs...)
			assert.False(t, ok, "a set with a hand-written rule has a fingerprint")
			assert.Equal(t, before, calls, "the fingerprint called the hand-written rule")
		})
	}
}

func TestFingerprintLookahead(t *testing.T) {
	sets := map[string]bytescan.Rule{
		"Keyword":         core.Keyword("if", core.ASCIIWord),
		"Keywords":        core.Keywords("if", "else"),
		"KeywordsIC":      core.KeywordsIgnoreCase("if", "else"),
		"FollowedBy":      core.FollowedBy(core.Literal("a"), core.Literal("b")),
		"NotFollowedBy":   core.NotFollowedBy(core.Literal("a"), core.Literal("b")),
		"inside Sequence": core.Sequence(core.Literal("x"), core.Keyword("if", core.ASCIIWord)),
	}
	for name, r := range sets {
		t.Run(name, func(t *testing.T) {
			_, ok := sumOf(fpRule{"A", core.Literal("a")}, fpRule{"L", r})
			assert.False(t, ok, "a set with a lookahead has a fingerprint")
		})
	}
}

// TestFingerprintEveryConstructor checks that every constructor of a pure
// core rule gives a rule with a fingerprint, also when the constructor is
// inlined into this package.
func TestFingerprintEveryConstructor(t *testing.T) {
	rules := map[string]bytescan.Rule{
		"Literal":              core.Literal("abc"),
		"Literal of one rune":  core.Literal("a"),
		"LiteralIgnoreCase":    core.LiteralIgnoreCase("abc"),
		"AnyLiteral":           core.AnyLiteral("a", "bc"),
		"AnyLiteralIgnoreCase": core.AnyLiteralIgnoreCase("a", "bc"),
		"Rune":                 core.Rune(core.ASCIIDigit),
		"RuneRun":              core.RuneRun(core.ASCIIDigit),
		"RuneRunMax":           core.RuneRunMax(core.ASCIIDigit, 3),
		"Sequence":             core.Sequence(core.Literal("a"), core.Literal("b")),
		"Choice":               core.Choice(core.Literal("a"), core.Literal("b")),
		"Optional":             core.Optional(core.Literal("a")),
		"ZeroOrMore":           core.ZeroOrMore(core.Literal("a")),
		"OneOrMore":            core.OneOrMore(core.Literal("a")),
		"Repeat":               core.Repeat(core.Literal("a"), 2, 3),
	}
	for name, r := range rules {
		t.Run(name, func(t *testing.T) {
			_, ok := sumOf(fpRule{"A", r})
			assert.True(t, ok, "a pure core rule has no fingerprint")
		})
	}
}

func TestFingerprintCallerClass(t *testing.T) {
	vowel := core.Class(func(r rune) bool {
		switch r {
		case 'a', 'e', 'i', 'o', 'u':
			return true
		}
		return false
	})
	sum := mustSum(t, fpRule{"V", core.RuneRun(vowel)})

	// The same answers, from another function, give the same fingerprint.
	assert.Equal(t, sum, mustSum(t, fpRule{"V", core.RuneRun(core.RuneSet("aeiou"))}))

	// Another answer for one rune gives another fingerprint.
	assert.NotEqual(t, sum, mustSum(t, fpRule{"V", core.RuneRun(core.RuneSet("aeiouy"))}))
	assert.NotEqual(t, sum, mustSum(t, fpRule{"V", core.RuneRun(vowel.Or(core.RuneSet("ÿ")))}))

	// An answer above U+00FF does not enter.
	assert.Equal(t, sum, mustSum(t, fpRule{"V", core.RuneRun(vowel.Or(core.RuneSet("Ā")))}))
}

func TestFingerprintPanickingClass(t *testing.T) {
	bad := core.Class(func(r rune) bool {
		if r == 0x80 {
			panic("bad class")
		}
		return r == 'a'
	})
	_, ok := sumOf(fpRule{"A", core.Literal("a")}, fpRule{"B", core.RuneRunMax(bad, 2)})
	assert.False(t, ok, "a set with a class that panics has a fingerprint")
}

func TestFingerprintCaseFolding(t *testing.T) {
	// 'k' matches 'K' and U+212A KELVIN SIGN, so the three literals are one.
	sum := mustSum(t, fpRule{"K", core.LiteralIgnoreCase("k")})
	assert.Equal(t, sum, mustSum(t, fpRule{"K", core.LiteralIgnoreCase("K")}))
	assert.Equal(t, sum, mustSum(t, fpRule{"K", core.LiteralIgnoreCase("K")}))
	assert.NotEqual(t, sum, mustSum(t, fpRule{"K", core.LiteralIgnoreCase("x")}))
	assert.NotEqual(t, sum, mustSum(t, fpRule{"K", core.Literal("k")}))

	sets := mustSum(t, fpRule{"K", core.AnyLiteralIgnoreCase("k", "ss")})
	assert.Equal(t, sets, mustSum(t, fpRule{"K", core.AnyLiteralIgnoreCase("SS", "K")}))
}

func TestFingerprintNoSet(t *testing.T) {
	_, ok := sumOf()
	assert.False(t, ok, "an empty set has a fingerprint")

	_, ok = fingerprint.Of([]fingerprint.Rule{{Type: "A", Start: "not a rule"}})
	assert.False(t, ok, "a set with a value that is not a rule has a fingerprint")

	_, ok = fingerprint.Of([]fingerprint.Rule{{Type: "A", Start: bytescan.Rule(nil)}})
	assert.False(t, ok, "a set with a nil rule has a fingerprint")

	_, ok = fingerprint.Of([]fingerprint.Rule{{Type: "A", Start: nil}})
	assert.False(t, ok, "a set with no rule value has a fingerprint")
}

func TestFingerprintUnicodeClassAboveLatin1(t *testing.T) {
	// unicode.IsLetter and a class of the same answers on U+0000 to U+00FF
	// share a fingerprint: only those answers enter.
	latin1Letter := core.Class(func(r rune) bool { return r <= 0xff && unicode.IsLetter(r) })
	assert.Equal(t,
		mustSum(t, fpRule{"L", core.Rune(core.UnicodeLetter)}),
		mustSum(t, fpRule{"L", core.Rune(latin1Letter)}))
}
