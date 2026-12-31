package core_test

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/rules/base"
	"github.com/xiam/bytescan/rules/core"
	"github.com/xiam/bytescan/rules/octet"
)

// The tests of the combined automaton of a rule set (automaton.go, "The
// generator" and "The proof of equal tokens" in
// docs/specs/production-mode.md). The automaton is stepped beside the VM,
// symbol by symbol, and its tokens are compared with those of a scanner on a
// byte cursor.

// autoSet is a rule set that the generator covers, with the bytes that its
// generated inputs are made of.
type autoSet struct {
	name     string
	rules    []core.AutomatonRule
	alphabet string
}

// autoSets returns the rule sets that the generator covers: the rule sets of
// the reference cases that it covers, the three scanners of markup, and sets
// built to reach its limits. A set is built anew for each call.
func autoSets() []autoSet {
	letter := core.ASCIILetter
	digit := core.ASCIIDigit
	ab := core.RuneSet("ab")
	inline, tag, value := markupSets()

	// A quoted string whose escapes are \", \\ and \u with two hex digits.
	hexEscape := core.Sequence(core.Literal("u"), core.Repeat(core.Rune(core.ASCIIHexDigit), 2, 2))
	escape := core.Sequence(core.Literal(`\`), core.Choice(core.Rune(core.RuneSet(`"\`)), hexEscape))
	quoted := base.QuotedWith('"', core.RuneSet(`"\`).Not(), escape)

	return []autoSet{
		// The reference cases that the generator covers: json, slip and
		// stream. The cases code and large have hand-written rules, which
		// it refuses (TestAutomatonRefusals). The input of json and
		// stream is text; their automata read it as bytes, as a scanner
		// on a byte cursor does.
		{name: "json", rules: jsonSet(), alphabet: "[]{}:,tfn\"\\u0-1.eE+ 9a"},
		{
			name:     "stream",
			alphabet: "az09= \n-",
			rules: []core.AutomatonRule{
				{Type: "WORD", Rule: core.Repeat(core.Rune(core.RuneRange('a', 'z').Or(core.RuneRange('0', '9'))), 1, 1000)},
				{Type: "EQUALS", Rule: core.Literal("=")},
				{Type: "SPACE", Rule: core.Literal(" ")},
				{Type: "NEWLINE", Rule: core.Literal("\n")},
			},
		},
		{
			name:     "slip",
			alphabet: "\xc0\xdb\xdc\xdd\x00a",
			rules: []core.AutomatonRule{
				{Type: "END", Rule: octet.Set(0xC0)},
				{Type: "DATA", Rule: core.RuneRunMax(bytesource.AnyByte.And(core.RuneSet(bytesource.Text("\xC0\xDB")).Not()), 1000)},
				{Type: "ESC_END", Rule: octet.Literal([]byte{0xDB, 0xDC})},
				{Type: "ESC_ESC", Rule: octet.Literal([]byte{0xDB, 0xDD})},
			},
		},

		// The three scanners of the case markup (internal/bench/markup.go).
		{name: "markup inline", rules: inline, alphabet: "<!-[]`\\a/ \r\n(?"},
		{name: "markup tag", rules: tag, alphabet: "a=/>_ \r\n1\""},
		{name: "markup value", rules: value, alphabet: "\"'a= \n>`"},

		// Ties: the rule registered first wins among matches of the same
		// length, in both orders.
		{
			name:     "tie, keyword first",
			alphabet: "if ",
			rules: []core.AutomatonRule{
				{Type: "IF", Rule: core.Literal("if")},
				{Type: "ID", Rule: core.RuneRun(letter)},
				{Type: "SP", Rule: core.Literal(" ")},
			},
		},
		{
			name:     "tie, identifier first",
			alphabet: "if ",
			rules: []core.AutomatonRule{
				{Type: "ID", Rule: core.RuneRun(letter)},
				{Type: "IF", Rule: core.Literal("if")},
				{Type: "SP", Rule: core.Literal(" ")},
			},
		},
		{
			name:     "tie, three rules on one text",
			alphabet: "abc",
			rules: []core.AutomatonRule{
				{Type: "A", Rule: core.AnyLiteral("a", "ab")},
				{Type: "B", Rule: core.Sequence(core.Literal("a"), core.Optional(core.Literal("b")))},
				{Type: "C", Rule: core.Choice(core.Literal("ab"), core.Literal("abc"))},
			},
		},

		// The end of input inside a token: every rule needs several bytes,
		// and the shorter inputs stop inside them.
		{
			name:     "end of input inside a token",
			alphabet: "<!-a>",
			rules: []core.AutomatonRule{
				{Type: "COMMENT", Rule: core.Literal("<!--")},
				{Type: "TAG", Rule: core.Sequence(core.Literal("<"), core.RuneRun(letter), core.Literal(">"))},
				{Type: "LT", Rule: core.Literal("<")},
			},
		},

		// The unknown token: most bytes match no rule.
		{
			name:     "unknown token",
			alphabet: "abcx",
			rules: []core.AutomatonRule{
				{Type: "AB", Rule: core.Literal("ab")},
				{Type: "ABC", Rule: core.Literal("abc")},
			},
		},

		// Counted repetitions.
		{
			name:     "counted repetitions",
			alphabet: "0ab-x",
			rules: []core.AutomatonRule{
				{Type: "DIGITS", Rule: core.Repeat(core.Rune(digit), 2, 4)},
				{Type: "ABS", Rule: core.Repeat(core.Literal("ab"), 0, 3)},
				{Type: "XS", Rule: core.RuneRunMax(core.RuneSet("x"), 5)},
				{Type: "DASHES", Rule: core.Repeat(core.Literal("-"), 3, -1)},
				{Type: "PAIR", Rule: core.Sequence(core.Repeat(core.Rune(ab), 1, 2), core.Literal("-"))},
			},
		},
		{
			// The start, 4094 counts and the dead state: the budget.
			name:     "a counted run at the budget",
			alphabet: "xy",
			rules: []core.AutomatonRule{
				{Type: "XS", Rule: core.RuneRunMax(core.RuneSet("x"), core.AutomatonBudget-2)},
			},
		},

		// Every kind of part of a pure core rule.
		{
			name:     "every core part",
			alphabet: "aAsSkK\"\\u0 \xe0\xc0",
			rules: []core.AutomatonRule{
				{Type: "QUOTED", Rule: quoted},
				{Type: "FOLD", Rule: core.Sequence(core.LiteralIgnoreCase("sk"), core.Optional(core.AnyLiteralIgnoreCase("s", "kk")))},
				{Type: "LATIN", Rule: core.LiteralIgnoreCase(bytesource.Text("\xe0a"))},
				{Type: "MANY", Rule: core.Sequence(core.ZeroOrMore(core.Literal("a")), core.Literal("aA"))},
				{Type: "WORDS", Rule: core.OneOrMore(core.Choice(core.Rune(letter), core.Literal(" ")))},
				{Type: "ANY", Rule: core.Rune(core.AnyRune)},
			},
		},
	}
}

// markupSets returns the rule sets of the three scanners of the case markup:
// markupScanners of internal/bench/markup.go, copied, because a test of this
// package cannot import internal/bench.
func markupSets() (inline, tag, value []core.AutomatonRule) {
	blank := core.RuneSet(" \t")
	tagBlank := core.RuneRun(core.RuneSet(" \t\v\f"))
	nl := core.Choice(core.Literal("\r\n"), core.Literal("\n"), core.Literal("\r"))
	other := core.Rune(core.AnyRune)
	escapable := core.RuneSet("!\"#$%&'()*+,-./:;=>?@[\\]^_`{|}~")
	nameStart := core.ASCIILetter.Or(core.RuneSet("_:"))
	nameRest := core.ASCIILetter.Or(core.ASCIIDigit).Or(core.RuneSet("_.:-"))
	tagRest := core.ASCIILetter.Or(core.ASCIIDigit).Or(core.RuneSet("-"))

	inline = []core.AutomatonRule{
		{Type: "NL", Rule: nl},
		{Type: "SP", Rule: core.RuneRun(blank)},
		{Type: "TICKS", Rule: core.RuneRun(core.RuneSet("`"))},
		{Type: "ESCAPE", Rule: core.Sequence(core.Literal("\\"), core.Rune(escapable))},
		{Type: "COMMENT", Rule: core.Literal("<!--")},
		{Type: "PI", Rule: core.Literal("<?")},
		{Type: "CDATA", Rule: core.Literal("<![CDATA[")},
		{Type: "DECL", Rule: core.Sequence(core.Literal("<!"), core.Rune(core.ASCIILetter))},
		{Type: "TAG", Rule: core.Sequence(core.Literal("<"), core.Optional(core.Literal("/")),
			core.Rune(core.ASCIILetter), core.Optional(core.RuneRun(tagRest)))},
		{Type: "IMAGE", Rule: core.Literal("![")},
		{Type: "LBRACK", Rule: core.Literal("[")},
		{Type: "LINKMID", Rule: core.Literal("](")},
		{Type: "RBRACK", Rule: core.Literal("]")},
		{Type: "TEXT", Rule: core.RuneRun(core.RuneSet(" \t\r\n`\\<[]!").Not())},
		{Type: "OTHER", Rule: other},
	}
	tag = []core.AutomatonRule{
		{Type: "NL", Rule: nl},
		{Type: "SP", Rule: tagBlank},
		{Type: "NAME", Rule: core.Sequence(core.Rune(nameStart), core.Optional(core.RuneRun(nameRest)))},
		{Type: "EQ", Rule: core.Literal("=")},
		{Type: "GT", Rule: core.Literal(">")},
		{Type: "SLASHGT", Rule: core.Literal("/>")},
		{Type: "OTHER", Rule: other},
	}
	value = []core.AutomatonRule{
		{Type: "NL", Rule: nl},
		{Type: "SP", Rule: tagBlank},
		{Type: "DQ", Rule: core.Sequence(core.Literal(`"`), core.Optional(core.RuneRun(core.RuneSet(`"`).Not())), core.Literal(`"`))},
		{Type: "SQ", Rule: core.Sequence(core.Literal(`'`), core.Optional(core.RuneRun(core.RuneSet(`'`).Not())), core.Literal(`'`))},
		{Type: "UNQUOTED", Rule: core.RuneRun(core.RuneSet(" \t\v\f\r\n\"'=<>`").Not())},
		{Type: "OTHER", Rule: other},
	}
	return inline, tag, value
}

// jsonSet returns the rule set of the reference case json (jsonRules of
// internal/bench/rules.go), copied.
func jsonSet() []core.AutomatonRule {
	unescaped := core.RuneSet(`"\`).Or(core.RuneRange(0x00, 0x1F)).Not()
	escape := core.Sequence(
		core.Literal(`\`),
		core.Choice(
			core.Rune(core.RuneSet(`"\/bfnrt`)),
			core.Sequence(core.Literal("u"), core.Repeat(core.Rune(core.ASCIIHexDigit), 4, 4)),
		),
	)
	noLeadingZeros := base.NoLeadingZeros()
	return []core.AutomatonRule{
		{Type: "BEGIN_ARRAY", Rule: core.Literal("[")},
		{Type: "BEGIN_OBJECT", Rule: core.Literal("{")},
		{Type: "END_ARRAY", Rule: core.Literal("]")},
		{Type: "END_OBJECT", Rule: core.Literal("}")},
		{Type: "NAME_SEPARATOR", Rule: core.Literal(":")},
		{Type: "VALUE_SEPARATOR", Rule: core.Literal(",")},
		{Type: "TRUE", Rule: core.Literal("true")},
		{Type: "FALSE", Rule: core.Literal("false")},
		{Type: "NULL", Rule: core.Literal("null")},
		{Type: "STRING", Rule: base.QuotedWith('"', unescaped, escape)},
		{Type: "NUMBER", Rule: core.Sequence(
			core.Optional(core.Literal("-")),
			core.Choice(base.Integer(noLeadingZeros), base.Float(noLeadingZeros)),
		)},
		{Type: "WHITESPACE", Rule: core.RuneRun(core.RuneSet(" \t\n\r"))},
	}
}

// autoToken is a token as the reference rule compares it: its type, its byte
// offset and its length in bytes.
type autoToken struct {
	typ      bytescan.TokenType
	off, len int
}

// vmTokens lexes in with a scanner of the rules of set on a byte cursor.
func vmTokens(t testing.TB, set autoSet, in []byte) []autoToken {
	t.Helper()
	sc := bytescan.NewWithCursor(bytesource.NewCursor(bytes.NewReader(in)))
	for _, r := range set.rules {
		sc.MustAddRule(r.Type, r.Rule)
	}
	require.False(t, matcher.InUse(sc), "the VM reference uses a generated matcher (see TestMain)")
	var out []autoToken
	for {
		tok, err := sc.Next()
		if err == io.EOF {
			return out
		}
		require.NoError(t, err)
		out = append(out, autoToken{tok.Type(), tok.ByteOffset(), tok.Len()})
		require.LessOrEqual(t, len(out), len(in), "set %s: more tokens than bytes", set.name)
	}
}

// vmRule is the state of one rule in vmStepper, as the VM keeps it
// (bytescan's ruleState).
type vmRule struct {
	rule       bytescan.Rule
	lastAccept int
	active     bool
}

// vmStepper steps the rules of a set over the symbols of one token as the VM
// does (rulesProcessor.processSymbol and pickBestMatch), so that the test
// can compare the VM with the automaton after each symbol. The tokens of a
// scanner check that it steps as the VM does.
type vmStepper struct {
	set   autoSet
	rules []vmRule
	buf   []bytescan.Symbol
}

// reset starts a token.
func (v *vmStepper) reset() {
	v.buf = v.buf[:0]
	v.rules = v.rules[:0]
	for _, r := range v.set.rules {
		v.rules = append(v.rules, vmRule{rule: r.Rule, lastAccept: -1, active: true})
	}
}

// step reads the symbol s with every active rule and returns the number of
// rules that are still active.
func (v *vmStepper) step(s bytescan.Symbol) int {
	v.buf = append(v.buf, s)
	active := 0
	for i := range v.rules {
		r := &v.rules[i]
		if !r.active {
			continue
		}
		// Follow a pushback chain over the symbols already read.
		next, state := r.rule(s)
		pushed := 0
		for state == bytescan.StatePushBack {
			pushed++
			if next == nil || pushed > len(v.buf) {
				next, state = nil, bytescan.StateReject
				break
			}
			next, state = next(v.buf[len(v.buf)-pushed])
		}

		// Record an accept, and keep the rule while it can read on. An
		// accept that counts the EOF symbol is discarded.
		keep := false
		switch state {
		case bytescan.StateAccept:
			if !s.IsEOF() || pushed > 0 {
				r.lastAccept = max(r.lastAccept, len(v.buf)-pushed)
			}
			keep = next != nil
		case bytescan.StateContinue:
			keep = next != nil
		}

		if keep && !s.IsEOF() {
			r.rule = next
			active++
		} else {
			r.active = false
		}
	}
	return active
}

// best returns the longest match recorded so far and its rule, the rule
// registered first among matches of the same length, or -1 and -1.
func (v *vmStepper) best() (rule, length int) {
	rule, length = -1, -1
	for i, r := range v.rules {
		if r.lastAccept > length {
			rule, length = i, r.lastAccept
		}
	}
	return rule, length
}

// compareSteps lexes in with the automaton a of set, beside the VM, and
// checks after each symbol that the automaton and the VM agree on whether a
// rule can read on and on the longest match so far and its rule. It returns
// the tokens of the automaton.
func compareSteps(t testing.TB, a *core.Automaton, set autoSet, in []byte) []autoToken {
	t.Helper()
	v := &vmStepper{set: set}
	var out []autoToken
	for at := 0; at < len(in); {
		v.reset()

		// The automaton's side: its state, and its longest match so far
		// and the rule of that match. n is the bytes read of the token.
		st := int32(0)
		rule, length := -1, -1
		n := 0
		for {
			if at+n == len(in) {
				// The end of input: the VM reads the EOF symbol and
				// decides; the automaton keeps its last match.
				v.step(bytescan.NewSymbol(bytescan.RuneEOF, bytescan.FlagEOF))
				break
			}
			b := in[at+n]
			active := v.step(bytescan.NewSymbol(rune(b), bytescan.FlagNone))
			st = a.Step(st, b)
			n++
			if r := a.Accept(st); r >= 0 {
				rule, length = r, n
			}

			vmRule, vmLength := v.best()
			sameAlive := (active > 0) == a.Alive(st)
			sameBest := vmRule == rule && vmLength == length
			if !sameAlive || !sameBest {
				require.Failf(t, "the automaton differs from the VM",
					"set %s, input %q, token at %d, after %q: VM active %d, best rule %d of %d bytes; automaton alive %v, best rule %d of %d bytes",
					set.name, in, at, in[at:at+n],
					active, vmRule, vmLength,
					a.Alive(st), rule, length,
				)
			}
			if active == 0 {
				break
			}
		}

		// The decision: the longest match, or the unknown token of one
		// byte.
		vmRule, vmLength := v.best()
		require.Equalf(t, [2]int{vmRule, vmLength}, [2]int{rule, length},
			"set %s, input %q, token at %d: the decision at the end of input", set.name, in, at)
		tok := autoToken{bytescan.TokenTypeUnknown, at, 1}
		if rule >= 0 {
			tok = autoToken{set.rules[rule].Type, at, length}
		}
		out = append(out, tok)
		at += tok.len
	}
	return out
}

// compareTokens checks that the automaton a of set gives the tokens of a
// scanner on in, stepped beside the VM.
func compareTokens(t testing.TB, a *core.Automaton, set autoSet, in []byte) {
	t.Helper()
	want := vmTokens(t, set, in)
	got := compareSteps(t, a, set, in)
	if fmt.Sprint(want) != fmt.Sprint(got) {
		require.Failf(t, "the automaton gives other tokens than the scanner",
			"set %s, input %q\nscanner:   %v\nautomaton: %v", set.name, in, want, got)
	}
}

// autoInputs returns the inputs of set: every string of its alphabet up to
// the length at which there are about 4000, and longer random strings of its
// alphabet and of any byte.
func autoInputs(set autoSet) [][]byte {
	// Every string of the alphabet, one length after the other.
	var out [][]byte
	level := [][]byte{nil}
	total := 1
	for total*len(set.alphabet) <= 4000 && len(level[0]) < 8 {
		total *= len(set.alphabet)
		var next [][]byte
		for _, s := range level {
			for i := 0; i < len(set.alphabet); i++ {
				longer := append(append([]byte(nil), s...), set.alphabet[i])
				next = append(next, longer)
			}
		}
		out = append(out, next...)
		level = next
	}

	// Random strings of the alphabet, with one byte in eight of any value.
	rng := rand.New(rand.NewSource(197))
	for i := 0; i < 200; i++ {
		in := make([]byte, 1+rng.Intn(200))
		for j := range in {
			if rng.Intn(8) == 0 {
				in[j] = byte(rng.Intn(256))
			} else {
				in[j] = set.alphabet[rng.Intn(len(set.alphabet))]
			}
		}
		out = append(out, in)
	}
	return out
}

// buildSet builds the automaton of set with the default budget.
func buildSet(t testing.TB, set autoSet) *core.Automaton {
	t.Helper()
	a, err := core.BuildAutomaton(set.rules, core.AutomatonBudget)
	require.NoErrorf(t, err, "set %s", set.name)
	return a
}

// TestAutomatonMatchesVM steps the automaton of each covered rule set beside
// the VM on every input of autoInputs, and compares its tokens with those of
// a scanner.
func TestAutomatonMatchesVM(t *testing.T) {
	for _, set := range autoSets() {
		set := set
		t.Run(set.name, func(t *testing.T) {
			t.Parallel()
			a := buildSet(t, set)
			states, classes, built := a.Size()
			t.Logf("%d rules: %d states (%d before minimization), %d byte classes", len(set.rules), states, built, classes)
			for _, in := range autoInputs(set) {
				compareTokens(t, a, set, in)
			}
		})
	}
}

// TestAutomatonLongTokens compares the automaton with the VM on tokens longer
// than the counted runs of stream and slip, which split them.
func TestAutomatonLongTokens(t *testing.T) {
	for _, set := range autoSets() {
		switch set.name {
		case "stream", "slip", "a counted run at the budget":
		default:
			continue
		}
		a := buildSet(t, set)
		for _, n := range []int{999, 1000, 1001, 2500, 4093, 4094, 4095} {
			for _, b := range []byte("ax") {
				in := append(bytes.Repeat([]byte{b}, n), '\n', b)
				compareTokens(t, a, set, in)
			}
		}
	}
}

// TestAutomatonSize checks that the automata are minimal and deterministic in
// their numbering: two builds of one set give the same automaton, and a set
// whose rules match the same text with the same tie-break gives one size.
func TestAutomatonSize(t *testing.T) {
	inline, tag, value := markupSets()
	for _, c := range []struct {
		name            string
		rules           []core.AutomatonRule
		states, classes int
	}{
		// One literal: the start, one state for each byte read, and the
		// state where nothing can read on.
		{"literal", []core.AutomatonRule{{Type: "L", Rule: core.Literal("abc")}}, 5, 4},
		// Two ways to write [ab]+ are one automaton.
		{"run", []core.AutomatonRule{{Type: "R", Rule: core.RuneRun(core.RuneSet("ab"))}}, 3, 2},
		{"run, composed", []core.AutomatonRule{{Type: "R", Rule: core.OneOrMore(core.Choice(core.Literal("a"), core.Literal("b")))}}, 3, 2},
		// A counted run of n: the start, n counts and the dead state.
		{"counted run", []core.AutomatonRule{{Type: "R", Rule: core.RuneRunMax(core.RuneSet("x"), 1000)}}, 1002, 2},
		{"markup inline", inline, -1, -1},
		{"markup tag", tag, -1, -1},
		{"markup value", value, -1, -1},
	} {
		a, err := core.BuildAutomaton(c.rules, core.AutomatonBudget)
		require.NoError(t, err, c.name)
		states, classes, built := a.Size()
		t.Logf("%s: %d states (%d before minimization), %d byte classes", c.name, states, built, classes)
		require.LessOrEqual(t, states, built, c.name)
		if c.states >= 0 {
			require.Equal(t, c.states, states, "%s: states", c.name)
			require.Equal(t, c.classes, classes, "%s: classes", c.name)
		}
		again, err := core.BuildAutomaton(c.rules, core.AutomatonBudget)
		require.NoError(t, err, c.name)
		for st := int32(0); int(st) < states; st++ {
			require.Equal(t, a.Accept(st), again.Accept(st), c.name)
			require.Equal(t, a.Alive(st), again.Alive(st), c.name)
			for b := 0; b < 256; b++ {
				require.Equal(t, a.Step(st, byte(b)), again.Step(st, byte(b)), c.name)
			}
		}
	}
}

// handWritten is a hand-written rule for a run of 'x': a rule that rules/core
// did not build.
func handWritten(s bytescan.Symbol) (bytescan.Rule, bytescan.State) {
	if !s.IsEOF() && s.Rune() == 'x' {
		return handWritten, bytescan.StateAccept
	}
	return nil, bytescan.StateReject
}

// panicsOnBang is a class of the letters a and b that panics on '!'.
func panicsOnBang(r rune) bool {
	if r == '!' {
		panic("panicsOnBang: '!'")
	}
	return r == 'a' || r == 'b'
}

// TestAutomatonRefusals checks that the generator refuses, whole, each rule
// set that it does not cover, and that the error names the first rule that
// it does not cover and the reason.
func TestAutomatonRefusals(t *testing.T) {
	ab := core.Rune(core.RuneSet("ab"))
	word := core.Literal("ok")
	for _, c := range []struct {
		name   string
		rules  []core.AutomatonRule
		budget int
		rule   int
		reason string
	}{
		{
			// The start, 4095 counts and the dead state: one over.
			name:   "a rule over the budget alone",
			rules:  []core.AutomatonRule{{Type: "OK", Rule: word}, {Type: "XS", Rule: core.RuneRunMax(core.RuneSet("x"), core.AutomatonBudget-1)}},
			rule:   1,
			reason: "the rule alone needs more than 4096 states, the budget",
		},
		{
			// (?:a|b)*a(?:a|b){14} must remember its last 15 runes.
			name:   "a rule that must remember its last 15 bytes",
			rules:  []core.AutomatonRule{{Type: "OVER", Rule: core.Sequence(core.ZeroOrMore(ab), core.Literal("a"), core.Repeat(ab, 14, 14))}},
			rule:   0,
			reason: "the rule alone needs more than 4096 states, the budget",
		},
		{
			// Each run fits; their product does not.
			name: "a set over the budget",
			rules: []core.AutomatonRule{
				{Type: "OK", Rule: word},
				{Type: "XS", Rule: core.RuneRunMax(core.RuneSet("xy"), 3000)},
				{Type: "XZ", Rule: core.Sequence(core.RuneRunMax(core.RuneSet("x"), 3000), core.Literal("z"))},
				{Type: "LATER", Rule: word},
			},
			rule:   2,
			reason: "with the rules before it, the automaton needs more than 4096 states, the budget",
		},
		{
			// A reason of one rule alone comes before the budget of the
			// set.
			name: "a set over the budget with a hand-written rule",
			rules: []core.AutomatonRule{
				{Type: "XS", Rule: core.RuneRunMax(core.RuneSet("xy"), 3000)},
				{Type: "XZ", Rule: core.Sequence(core.RuneRunMax(core.RuneSet("x"), 3000), core.Literal("z"))},
				{Type: "HAND", Rule: handWritten},
			},
			rule:   2,
			reason: "it is not a rule that rules/core built",
		},
		{
			name: "a set over a small budget",
			rules: []core.AutomatonRule{
				{Type: "ABC", Rule: core.Literal("abc")},
				{Type: "DEF", Rule: core.Literal("def")},
				{Type: "GHI", Rule: core.Literal("ghi")},
			},
			// abc and def need 8 states together, with ghi 11.
			budget: 8,
			rule:   2,
			reason: "with the rules before it, the automaton needs more than 8 states, the budget",
		},
		{
			name:   "Keyword",
			rules:  []core.AutomatonRule{{Type: "OK", Rule: word}, {Type: "IF", Rule: core.Keyword("if", core.ASCIIWord)}},
			rule:   1,
			reason: "it has a lookahead (FollowedBy, NotFollowedBy, Keyword or Keywords)",
		},
		{
			name:   "Keywords",
			rules:  []core.AutomatonRule{{Type: "KW", Rule: core.Keywords("if", "else")}},
			rule:   0,
			reason: "it has a lookahead (FollowedBy, NotFollowedBy, Keyword or Keywords)",
		},
		{
			name:   "FollowedBy",
			rules:  []core.AutomatonRule{{Type: "F", Rule: core.FollowedBy(word, core.Literal("!"))}},
			rule:   0,
			reason: "it has a lookahead (FollowedBy, NotFollowedBy, Keyword or Keywords)",
		},
		{
			name:   "NotFollowedBy inside a sequence",
			rules:  []core.AutomatonRule{{Type: "N", Rule: core.Sequence(core.Literal("<"), core.NotFollowedBy(word, core.Literal("!")))}},
			rule:   0,
			reason: "it has a lookahead (FollowedBy, NotFollowedBy, Keyword or Keywords)",
		},
		{
			name:   "a lookahead in base",
			rules:  []core.AutomatonRule{{Type: "OK", Rule: word}, {Type: "NUMBER", Rule: base.TextNumber(',', '.')}},
			rule:   1,
			reason: "it has a lookahead (FollowedBy, NotFollowedBy, Keyword or Keywords)",
		},
		{
			name:   "a hand-written rule",
			rules:  []core.AutomatonRule{{Type: "OK", Rule: word}, {Type: "HAND", Rule: handWritten}, {Type: "IF", Rule: core.Keyword("if", core.ASCIIWord)}},
			rule:   1,
			reason: "it is not a rule that rules/core built",
		},
		{
			name:   "AtLineStart",
			rules:  []core.AutomatonRule{{Type: "BOL", Rule: core.AtLineStart(word)}},
			rule:   0,
			reason: "it is not a rule that rules/core built",
		},
		{
			name:   "a hand-written part",
			rules:  []core.AutomatonRule{{Type: "PART", Rule: core.Sequence(word, handWritten)}},
			rule:   0,
			reason: "it has a part that rules/core did not build",
		},
		{
			name:   "a hand-written part and a lookahead",
			rules:  []core.AutomatonRule{{Type: "BOTH", Rule: core.Sequence(core.Keyword("if", core.ASCIIWord), handWritten)}},
			rule:   0,
			reason: "it has a part that rules/core did not build",
		},
		{
			name:   "a nil rule",
			rules:  []core.AutomatonRule{{Type: "OK", Rule: word}, {Type: "NIL"}},
			rule:   1,
			reason: "the rule is nil",
		},
		{
			name:   "a class that panics",
			rules:  []core.AutomatonRule{{Type: "P", Rule: core.RuneRun(panicsOnBang)}},
			rule:   0,
			reason: "a class panicked on the byte 0x21: panicsOnBang: '!'",
		},
	} {
		budget := c.budget
		if budget == 0 {
			budget = core.AutomatonBudget
		}
		a, err := core.BuildAutomaton(c.rules, budget)
		require.Nil(t, a, c.name)
		require.Error(t, err, c.name)
		rule, reason, ok := core.AutomatonRefusal(err)
		require.True(t, ok, "%s: %v", c.name, err)
		require.Equal(t, c.rule, rule, "%s: %v", c.name, err)
		require.Equal(t, c.reason, reason, c.name)
		require.Equal(t,
			fmt.Sprintf("core: rule %d (%s) is not covered by the generator: %s", c.rule+1, c.rules[c.rule].Type, c.reason),
			err.Error(), c.name)
	}
}

// panicsNilOnBang is a class of the letters a and b that panics with a nil
// value on '!'.
func panicsNilOnBang(r rune) bool {
	if r == '!' {
		panic(nil)
	}
	return r == 'a' || r == 'b'
}

// TestAutomatonRefusesNilPanic checks that a class that panics with a nil
// value is refused, also with GODEBUG panicnil=1, where recover returns nil
// for panic(nil). An automaton built up to the panic would give other
// tokens than the VM.
func TestAutomatonRefusesNilPanic(t *testing.T) {
	check := func(t *testing.T) {
		rules := []core.AutomatonRule{{Type: "P", Rule: core.RuneRun(panicsNilOnBang)}}
		a, err := core.BuildAutomaton(rules, core.AutomatonBudget)
		require.Nil(t, a)
		rule, reason, ok := core.AutomatonRefusal(err)
		require.True(t, ok, "%v", err)
		require.Equal(t, 0, rule)
		require.True(t, strings.HasPrefix(reason, "a class panicked on the byte 0x21: "), reason)
	}

	t.Run("default", check)
	t.Run("GODEBUG panicnil=1", func(t *testing.T) {
		t.Setenv("GODEBUG", "panicnil=1")
		check(t)
	})
}

// TestAutomatonEmptySet checks that a set without rules gives the unknown
// token for each byte, as the VM does.
func TestAutomatonEmptySet(t *testing.T) {
	a, err := core.BuildAutomaton(nil, core.AutomatonBudget)
	require.NoError(t, err)
	got := compareSteps(t, a, autoSet{name: "empty"}, []byte("ab"))
	require.Equal(t, []autoToken{{bytescan.TokenTypeUnknown, 0, 1}, {bytescan.TokenTypeUnknown, 1, 1}}, got)
}

// fuzzSets holds the covered rule sets and their automata, built once for
// FuzzAutomatonMatchesVM.
var fuzzSets = sync.OnceValues(func() ([]autoSet, []*core.Automaton) {
	sets := autoSets()
	automata := make([]*core.Automaton, len(sets))
	for i, set := range sets {
		a, err := core.BuildAutomaton(set.rules, core.AutomatonBudget)
		if err != nil {
			panic(err)
		}
		automata[i] = a
	}
	return sets, automata
})

// FuzzAutomatonMatchesVM is the differential fuzz test of the automaton: any
// bytes, each covered rule set, the automaton stepped beside the VM and the
// tokens of a scanner.
func FuzzAutomatonMatchesVM(f *testing.F) {
	for _, seed := range []string{
		"", "a", `{"a": [1.5e-3, -0, true, "\\u00e9"]}`, "<!-- x -->", "<a href=\"x\">[t](u)</a>\r\n", "if iffy if", "\xc0\xdb\xdc\xdb\xdd\xc0",
		"ab\\u00\"sK\xe0A", strings.Repeat("x", 1100), "word=1 w0rd\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		sets, automata := fuzzSets()
		for i, set := range sets {
			compareTokens(t, automata[i], set, in)
		}
	})
}
