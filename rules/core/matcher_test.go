package core_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/modes"
	"github.com/xiam/bytescan/rules/core"
)

// The tests of the matcher path (docs/specs/production-mode.md, "The matcher
// path", "When a scanner uses the VM", "Turning it off"). They register the
// automaton that the generator builds for a rule set, as generated code will,
// and compare a scanner on the matcher path with a scanner on the VM: every
// token, with its text, its span and its lookahead record, and every error.

// tagDefault is the setting of matcher.UseVM when the program starts: true in
// the build with the tag bytescan_vm.
var tagDefault bool

// TestMain runs every test of this package on the VM, so that the scanner of
// another test, such as the VM reference of the automaton tests (vmTokens),
// never runs on a matcher that a test registered. A test of the matcher path
// lifts the switch while its scanner chooses its path (newScanner).
func TestMain(m *testing.M) {
	tagDefault = matcher.UseVM(true)
	os.Exit(m.Run())
}

// encoded builds the automaton of rules and returns the fingerprint of the set
// and the encoding of its tables, as generated code passes them to
// matcher.Register.
func encoded(t testing.TB, rules []core.AutomatonRule) (fp, blob string) {
	t.Helper()
	a, err := core.BuildAutomaton(rules, core.AutomatonBudget)
	require.NoError(t, err)
	fp, ok := core.Fingerprint(rules)
	require.True(t, ok, "the rule set has no fingerprint")
	return fp, a.Encode()
}

// register registers the automaton of rules under the fingerprint of the set,
// as generated code does.
func register(t testing.TB, rules []core.AutomatonRule) {
	t.Helper()
	matcher.Register(encoded(t, rules))
}

// newScanner returns a scanner of rules on cur, which has chosen its path.
// With vm false, the switch matcher.UseVM is lifted while it chooses, so it
// uses a registered matcher when it may. The tests of this file do not run in
// parallel, so no other test sees the switch lifted.
func newScanner(t testing.TB, cur bytescan.Cursor, rules []core.AutomatonRule, vm bool, opts ...bytescan.Option) *bytescan.Scanner {
	t.Helper()
	sc := bytescan.NewWithCursorOptions(cur, opts...)
	for _, r := range rules {
		sc.MustAddRule(r.Type, r.Rule)
	}
	was := matcher.UseVM(vm)
	defer matcher.UseVM(was)
	matcher.InUse(sc)
	return sc
}

// pair returns two scanners of rules, one on the VM and one on the matcher
// path, each on its own byte cursor over in, and fails when the second does not
// use the matcher.
func pair(t testing.TB, rules []core.AutomatonRule, in func() io.Reader, opts ...bytescan.Option) (vm, gen *bytescan.Scanner) {
	t.Helper()
	vm = newScanner(t, bytesource.NewCursor(in()), rules, true, opts...)
	gen = newScanner(t, bytesource.NewCursor(in()), rules, false, opts...)
	require.False(t, matcher.InUse(vm), "the VM scanner uses a matcher")
	require.True(t, matcher.InUse(gen), "the scanner does not use its registered matcher")
	return vm, gen
}

// lexed is one result of a call of Next, as the tests compare it.
type lexed struct {
	typ  bytescan.TokenType
	text string
	span string
	la   bytescan.Lookahead
	err  string
}

func (l lexed) String() string {
	if l.err != "" {
		return "error " + l.err
	}
	return fmt.Sprintf("%s %q %s %+v", l.typ, l.text, l.span, l.la)
}

// spanOf describes a span by the byte offset, the rune offset, the line and
// the column of both its ends.
func spanOf(s cursor.Span) string {
	at := func(p cursor.Pos) string {
		return fmt.Sprintf("%d/%d/%d:%d", p.ByteOffset(), p.RuneOffset(), p.Line(), p.Column())
	}
	return at(s.Start()) + "-" + at(s.End())
}

// next is one call of Next on a scanner, or on a mode driver, with its
// lookahead record when it has one.
type next func() (*bytescan.Token, bytescan.Lookahead, error)

// lexAll calls next until the end of input, or until an error other than
// ErrMoreInput, which a later call recovers from, and records each result.
func lexAll(next next) []lexed {
	var out []lexed
	for i := 0; i < 1<<20; i++ {
		tok, la, err := next()
		switch {
		case err == io.EOF:
			return out
		case err != nil:
			out = append(out, lexed{err: err.Error()})
			if !errors.Is(err, bytescan.ErrMoreInput) {
				return out
			}
		default:
			out = append(out, lexed{typ: tok.Type(), text: tok.Text(), span: spanOf(tok.Span()), la: la})
		}
	}
	return append(out, lexed{err: "no end of input"})
}

// requireSame fails when the two paths lexed differently.
func requireSame(t testing.TB, name string, vm, gen []lexed) {
	t.Helper()
	if len(vm) == len(gen) {
		same := true
		for i := range vm {
			same = same && vm[i] == gen[i]
		}
		if same {
			return
		}
	}
	for i := 0; i < len(vm) || i < len(gen); i++ {
		var v, g lexed
		if i < len(vm) {
			v = vm[i]
		}
		if i < len(gen) {
			g = gen[i]
		}
		if v != g {
			require.Failf(t, "the matcher path differs from the VM", "%s: result %d: VM %v, matcher %v", name, i, v, g)
		}
	}
}

// TestMatcherPathMatchesVM lexes every input of autoInputs with both paths, for
// each rule set that the generator covers: the covered reference cases json,
// slip and stream, the three scanners of markup, and the sets built to reach
// the limits of the generator.
func TestMatcherPathMatchesVM(t *testing.T) {
	for _, set := range autoSets() {
		t.Run(set.name, func(t *testing.T) {
			register(t, set.rules)
			for _, in := range autoInputs(set) {
				vm, gen := pair(t, set.rules, func() io.Reader { return bytes.NewReader(in) })
				requireSame(t, fmt.Sprintf("%q", in), lexAll(vm.NextLookahead), lexAll(gen.NextLookahead))
			}
		})
	}
}

// markupText returns Markdown-like text for the mode driver of markup: random
// fragments that switch between its three scanners, with bytes of any value
// among them.
func markupText(rng *rand.Rand) []byte {
	fragments := []string{
		"word", " ", "\n", "\r\n", "`code`", "[link](/url)", "![img](a.png)", `\*`, `\[`,
		"<b>", "</b>", `<a href="/x" id='y' n=v>`, "<br/>", "<!-- c -->", "<?pi", "<![CDATA[",
		"<!DOCTYPE", "<a\n", "<a =", "<a b=>", "<<", "[[", "é", "\x00", "\xff",
	}
	var b bytes.Buffer
	for n := rng.Intn(40); n > 0; n-- {
		b.WriteString(fragments[rng.Intn(len(fragments))])
	}
	return b.Bytes()
}

// markupDriver builds the three scanners of markup on cur and the driver of
// the case markup over them (markupDriver of internal/bench/markup.go,
// copied).
func markupDriver(t testing.TB, cur *cursor.Reader, vm bool) *modes.Driver {
	t.Helper()
	inlineRules, tagRules, valueRules := markupSets()
	inline := newScanner(t, cur, inlineRules, vm)
	tag := newScanner(t, cur, tagRules, vm)
	value := newScanner(t, cur, valueRules, vm)
	for _, sc := range []*bytescan.Scanner{inline, tag, value} {
		require.Equal(t, !vm, matcher.InUse(sc))
	}
	return modes.New(cur, inline, modes.WithSwitch(func(active *bytescan.Scanner, tok *bytescan.Token) *bytescan.Scanner {
		switch active {
		case inline:
			if tok.Type() == "TAG" {
				return tag
			}
		case tag:
			switch tok.Type() {
			case "EQ":
				return value
			case "GT", "SLASHGT", "NL", "OTHER":
				return inline
			}
		case value:
			if tok.Type() == "NL" {
				return inline
			}
			return tag
		}
		return nil
	}))
}

// TestMatcherPathMarkup lexes Markdown-like text with the three scanners of
// markup on one byte cursor, switched by their mode driver, with both paths.
func TestMatcherPathMarkup(t *testing.T) {
	inline, tag, value := markupSets()
	for _, set := range [][]core.AutomatonRule{inline, tag, value} {
		register(t, set)
	}
	rng := rand.New(rand.NewSource(199))
	for i := 0; i < 300; i++ {
		in := markupText(rng)
		lex := func(vm bool) []lexed {
			d := markupDriver(t, bytesource.NewCursor(bytes.NewReader(in)), vm)
			return lexAll(func() (*bytescan.Token, bytescan.Lookahead, error) {
				tok, err := d.Next()
				return tok, bytescan.Lookahead{}, err
			})
		}
		requireSame(t, fmt.Sprintf("%q", in), lex(true), lex(false))
	}
}

// chunkSource returns its input in chunks of size bytes, with
// cursor.ErrMoreInput after each chunk but the last.
type chunkSource struct {
	in    []byte
	size  int
	ready bool
}

func (s *chunkSource) Read(p []byte) (int, error) {
	if len(s.in) == 0 {
		return 0, io.EOF
	}
	if !s.ready {
		s.ready = true
		return 0, cursor.ErrMoreInput
	}
	s.ready = false
	n := copy(p, s.in[:min(s.size, len(s.in))])
	s.in = s.in[n:]
	return n, nil
}

// TestMatcherPathMoreInput lexes input that arrives in chunks, with
// ErrMoreInput between them, with both paths: an unfinished token is lexed
// again from its start once more input arrives.
func TestMatcherPathMoreInput(t *testing.T) {
	for _, set := range autoSets()[:3] { // json, stream and slip
		t.Run(set.name, func(t *testing.T) {
			register(t, set.rules)
			inputs := autoInputs(set)
			for _, in := range inputs[len(inputs)-50:] {
				for _, size := range []int{1, 2, 3, 7} {
					vm, gen := pair(t, set.rules, func() io.Reader { return &chunkSource{in: in, size: size} })
					vmOut, genOut := lexAll(vm.NextLookahead), lexAll(gen.NextLookahead)
					requireSame(t, fmt.Sprintf("%q in chunks of %d", in, size), vmOut, genOut)
				}
			}
		})
	}
}

// TestMatcherPathTokenBound lexes with a bound on the bytes of a token, with
// both paths: a token over the bound fails the same way.
func TestMatcherPathTokenBound(t *testing.T) {
	for _, set := range autoSets()[:3] { // json, stream and slip
		t.Run(set.name, func(t *testing.T) {
			register(t, set.rules)
			inputs := autoInputs(set)
			for _, in := range inputs[len(inputs)-50:] {
				for _, bound := range []int{1, 2, 4, 9} {
					vm, gen := pair(t, set.rules, func() io.Reader { return bytes.NewReader(in) }, bytescan.WithMaxTokenBytes(bound))
					requireSame(t, fmt.Sprintf("%q with a bound of %d", in, bound), lexAll(vm.NextLookahead), lexAll(gen.NextLookahead))
				}
			}
		})
	}
}

// TestMatcherPathRewind rewinds the cursor to a checkpoint between tokens and
// lexes the input again from there, with both paths.
func TestMatcherPathRewind(t *testing.T) {
	set := autoSets()[0] // json
	register(t, set.rules)
	inputs := autoInputs(set)
	for _, in := range inputs[len(inputs)-50:] {
		lex := func(vm bool) []lexed {
			cur := bytesource.NewCursor(bytes.NewReader(in))
			sc := newScanner(t, cur, set.rules, vm)
			require.Equal(t, !vm, matcher.InUse(sc))
			var out []lexed
			one := func() bool {
				tok, la, err := sc.NextLookahead()
				if err != nil {
					out = append(out, lexed{err: err.Error()})
					return false
				}
				out = append(out, lexed{typ: tok.Type(), text: tok.Text(), span: spanOf(tok.Span()), la: la})
				return true
			}
			// Two tokens, a checkpoint, three tokens, the rewind, then the
			// rest of the input.
			for i := 0; i < 2 && one(); i++ {
			}
			mark := cur.Checkpoint()
			for i := 0; i < 3 && one(); i++ {
			}
			require.NoError(t, mark.Reset())
			_ = mark.Release()
			return append(out, lexAll(sc.NextLookahead)...)
		}
		requireSame(t, fmt.Sprintf("%q", in), lex(true), lex(false))
	}
}

// eligibleSet is a rule set that the generator covers, for the tests of the
// cursor: words, spaces, a literal of a byte above 0x7F, and any other rune.
func eligibleSet() []core.AutomatonRule {
	return []core.AutomatonRule{
		{Type: "WORD", Rule: core.RuneRun(core.ASCIILetter)},
		{Type: "SP", Rule: core.RuneRun(core.RuneSet(" \n"))},
		{Type: "LATIN", Rule: core.LiteralIgnoreCase(bytesource.Text("\xe9"))},
		{Type: "ANY", Rule: core.Rune(core.AnyRune)},
	}
}

// customCursor is a Cursor of the caller. It embeds a *cursor.Reader, but it is
// not one, so the scanner does not know its mode.
type customCursor struct {
	*cursor.Reader
}

// TestMatcherEligibility checks that only a scanner whose cursor is proven to
// read bytes uses the matcher of its rule set. The same rules on a UTF-8 text
// cursor, or on a cursor of the caller, use the VM, with the same tokens,
// spans and errors as a scanner that the switch keeps on the VM. The input has
// runes above U+00FF, which a matcher over bytes cannot read.
func TestMatcherEligibility(t *testing.T) {
	set := eligibleSet()
	register(t, set)

	text := "héllo Ω wörld 日本\nÉté ā\xff\xc3 x"
	cursors := []struct {
		name    string
		new     func(in string) bytescan.Cursor
		matcher bool
	}{
		{name: "byte cursor", new: func(in string) bytescan.Cursor { return bytesource.NewCursor(strings.NewReader(in)) }, matcher: true},
		{name: "byte reader", new: func(in string) bytescan.Cursor { return cursor.NewByteReader(strings.NewReader(in)) }, matcher: true},
		{name: "text cursor", new: func(in string) bytescan.Cursor { return cursor.NewReader(strings.NewReader(in)) }},
		{name: "rune cursor", new: func(in string) bytescan.Cursor { return cursor.NewRuneReader(strings.NewReader(in)) }},
		{name: "custom text cursor", new: func(in string) bytescan.Cursor { return customCursor{cursor.NewReader(strings.NewReader(in))} }},
		{name: "custom cursor over bytes", new: func(in string) bytescan.Cursor {
			return customCursor{cursor.NewByteReader(strings.NewReader(in))}
		}},
	}
	for _, c := range cursors {
		t.Run(c.name, func(t *testing.T) {
			for _, bound := range []int{0, 3} {
				var opts []bytescan.Option
				if bound > 0 {
					opts = append(opts, bytescan.WithMaxTokenBytes(bound))
				}
				vm := newScanner(t, c.new(text), set, true, opts...)
				sc := newScanner(t, c.new(text), set, false, opts...)
				require.False(t, matcher.InUse(vm))
				require.Equal(t, c.matcher, matcher.InUse(sc), "the path of the scanner")
				requireSame(t, fmt.Sprintf("bound %d", bound), lexAll(vm.NextLookahead), lexAll(sc.NextLookahead))
			}
		})
	}

	// On a text cursor, a rune above U+00FF is one token of its own, as the
	// VM gives it.
	sc := newScanner(t, cursor.NewReader(strings.NewReader("aā")), set, false)
	require.False(t, matcher.InUse(sc))
	out := lexAll(sc.NextLookahead)
	require.Len(t, out, 2)
	assert.Equal(t, lexed{typ: "ANY", text: "ā", span: "1/1/1:1-3/2/1:2"}, lexed{typ: out[1].typ, text: out[1].text, span: out[1].span})

	// New builds a text cursor for a reader.
	byNew := bytescan.New(strings.NewReader(text))
	for _, r := range set {
		byNew.MustAddRule(r.Type, r.Rule)
	}
	was := matcher.UseVM(false)
	defer matcher.UseVM(was)
	assert.False(t, matcher.InUse(byNew), "a scanner of New")
}

// TestMatcherNotRegistered checks that a scanner uses the VM when no matcher
// is registered for its rule set: a set that was never registered, and a set
// that differs from a registered one by the order of its rules, by a token
// type or by a rule.
func TestMatcherNotRegistered(t *testing.T) {
	set := []core.AutomatonRule{
		{Type: "AB", Rule: core.Literal("ab")},
		{Type: "A", Rule: core.Literal("a")},
		{Type: "X", Rule: core.RuneRun(core.RuneSet("x"))},
	}
	unregistered := []core.AutomatonRule{{Type: "NEVER", Rule: core.Literal("never registered")}}
	register(t, set)

	swapped := []core.AutomatonRule{set[1], set[0], set[2]}
	renamed := []core.AutomatonRule{set[0], set[1], {Type: "Y", Rule: set[2].Rule}}
	edited := []core.AutomatonRule{set[0], set[1], {Type: "X", Rule: core.RuneRun(core.RuneSet("xy"))}}
	fewer := set[:2]
	for name, rules := range map[string][]core.AutomatonRule{
		"registered": set, "never registered": unregistered, "rules swapped": swapped,
		"a type renamed": renamed, "a rule edited": edited, "a rule fewer": fewer,
	} {
		sc := newScanner(t, bytesource.NewCursor(strings.NewReader("abaxxa")), rules, false)
		assert.Equalf(t, name == "registered", matcher.InUse(sc), "%s: the path of the scanner", name)
		vm := newScanner(t, bytesource.NewCursor(strings.NewReader("abaxxa")), rules, true)
		requireSame(t, name, lexAll(vm.NextLookahead), lexAll(sc.NextLookahead))
	}

	// A scanner with a hand-written rule has no fingerprint.
	hand := append([]core.AutomatonRule{}, set...)
	hand = append(hand, core.AutomatonRule{Type: "HAND", Rule: handWritten})
	assert.False(t, matcher.InUse(newScanner(t, bytesource.NewCursor(strings.NewReader("ab")), hand, false)))

	// A scanner with no rule uses neither path.
	assert.False(t, matcher.InUse(newScanner(t, bytesource.NewCursor(strings.NewReader("ab")), nil, false)))
}

// TestMatcherChoiceOnce checks that a scanner chooses its path once, when it
// builds its rules, and again only after a rule is added.
func TestMatcherChoiceOnce(t *testing.T) {
	set := []core.AutomatonRule{
		{Type: "ONCE", Rule: core.Literal("once")},
		{Type: "SP", Rule: core.Literal(" ")},
	}
	register(t, set)

	// The set without its last rule has no matcher.
	sc := newScanner(t, bytesource.NewCursor(strings.NewReader("once once")), set[:1], false)
	require.False(t, matcher.InUse(sc))

	// matcher.UseVM changes nothing for a scanner that has chosen.
	was := matcher.UseVM(false)
	defer matcher.UseVM(was)
	tok, err := sc.Next()
	require.NoError(t, err)
	assert.Equal(t, "once", tok.Text())
	require.False(t, matcher.InUse(sc))

	// A new rule makes the scanner choose again, with the switch as it is
	// then.
	sc.MustAddRule(set[1].Type, set[1].Rule)
	require.True(t, matcher.InUse(sc), "the complete set has a matcher")
	matcher.UseVM(true)
	require.True(t, matcher.InUse(sc), "the switch changed a scanner that has chosen")
	tok, err = sc.Next()
	require.NoError(t, err)
	assert.Equal(t, bytescan.TokenType("SP"), tok.Type())
}

// TestUseVM checks the two ways to force the VM: the build tag bytescan_vm,
// which sets the switch when the program starts, and the switch matcher.UseVM.
func TestUseVM(t *testing.T) {
	assert.Equal(t, tagForcesVM, tagDefault, "the setting of matcher.UseVM when the program starts")

	set := eligibleSet()
	register(t, set)
	for _, vm := range []bool{true, false, tagDefault} {
		sc := newScanner(t, bytesource.NewCursor(strings.NewReader("abc")), set, vm)
		assert.Equalf(t, !vm, matcher.InUse(sc), "matcher.UseVM(%t)", vm)
	}

	was := matcher.UseVM(false)
	assert.False(t, matcher.UseVM(was), "matcher.UseVM returns the setting before the call")
}

// TestMatcherConcurrentScanners runs scanners that share one matcher in
// several goroutines, for the race detector.
func TestMatcherConcurrentScanners(t *testing.T) {
	set := autoSets()[0] // json
	register(t, set.rules)
	in := []byte(`{"a": [1, -2.5e3, true, null, "xé"], "b": {}}`)
	scanners := make([]*bytescan.Scanner, 8)
	for i := range scanners {
		scanners[i] = newScanner(t, bytesource.NewCursor(bytes.NewReader(in)), set.rules, false)
		require.True(t, matcher.InUse(scanners[i]))
	}
	want := lexAll(newScanner(t, bytesource.NewCursor(bytes.NewReader(in)), set.rules, true).NextLookahead)

	var wg sync.WaitGroup
	results := make([][]lexed, len(scanners))
	for i, sc := range scanners {
		wg.Add(1)
		go func(i int, sc *bytescan.Scanner) {
			defer wg.Done()
			results[i] = lexAll(sc.NextLookahead)
		}(i, sc)
	}
	wg.Wait()
	for i, got := range results {
		requireSame(t, fmt.Sprintf("scanner %d", i), want, got)
	}
}

// TestMatcherTablesRoundTrip encodes the automaton of a rule set, registers
// it, and lexes through a scanner that uses it, with the tokens of the VM.
func TestMatcherTablesRoundTrip(t *testing.T) {
	set := []core.AutomatonRule{
		{Type: "TRIP", Rule: core.Literal("trip")},
		{Type: "WORD", Rule: core.RuneRun(core.ASCIILetter)},
		{Type: "SP", Rule: core.Literal(" ")},
	}
	fp, blob := encoded(t, set)
	version, n := binary.Uvarint([]byte(blob))
	require.Positive(t, n)
	assert.Equal(t, core.CodeFormatVersion, version, "the tables start with the format version")

	matcher.Register(fp, blob)
	in := func() io.Reader { return strings.NewReader("trip trips round trip x") }
	vm, gen := pair(t, set, in)
	requireSame(t, "round trip", lexAll(vm.NextLookahead), lexAll(gen.NextLookahead))
}

// withVersion returns blob with its format version replaced by version.
func withVersion(t testing.TB, blob string, version uint64) string {
	t.Helper()
	_, n := binary.Uvarint([]byte(blob))
	require.Positive(t, n)
	return string(binary.AppendUvarint(nil, version)) + blob[n:]
}

// TestMatcherOtherFormatIgnored checks that tables in another format than the
// current one are ignored: matcher.Register does not panic, and the scanner of
// those rules uses the VM. Code generated by another version of bytescan keeps
// compiling and falls back to the VM.
func TestMatcherOtherFormatIgnored(t *testing.T) {
	set := []core.AutomatonRule{
		{Type: "OLD", Rule: core.Literal("old")},
		{Type: "SP", Rule: core.Literal(" ")},
	}
	fp, blob := encoded(t, set)
	for _, version := range []uint64{0, core.CodeFormatVersion + 1, 1 << 40} {
		other := withVersion(t, blob, version)
		require.NotPanicsf(t, func() { matcher.Register(fp, other) }, "format version %d", version)
		require.NotPanicsf(t, func() { matcher.Register(fp, other[:len(other)/2]) }, "truncated, format version %d", version)
	}

	sc := newScanner(t, bytesource.NewCursor(strings.NewReader("old old")), set, false)
	assert.False(t, matcher.InUse(sc), "a scanner uses tables of another format")
	vm := newScanner(t, bytesource.NewCursor(strings.NewReader("old old")), set, true)
	requireSame(t, "another format", lexAll(vm.NextLookahead), lexAll(sc.NextLookahead))
}

// TestMatcherMalformedTablesPanic checks that tables in the current format
// that do not decode make matcher.Register panic, and register nothing.
func TestMatcherMalformedTablesPanic(t *testing.T) {
	set := []core.AutomatonRule{
		{Type: "BAD", Rule: core.Literal("bad")},
		{Type: "SP", Rule: core.Literal(" ")},
	}
	fp, blob := encoded(t, set)
	for name, bad := range map[string]string{
		"truncated":        blob[:len(blob)-1],
		"a byte after":     blob + "x",
		"no version":       "",
		"only the version": withVersion(t, "\x00", core.CodeFormatVersion),
	} {
		assert.Panicsf(t, func() { matcher.Register(fp, bad) }, "%s tables", name)
	}

	sc := newScanner(t, bytesource.NewCursor(strings.NewReader("bad")), set, false)
	assert.False(t, matcher.InUse(sc), "malformed tables were registered")
}

// TestMatcherUnknownTypedRule checks a rule whose type is TokenTypeUnknown. The
// VM decides its match as the unknown token of one symbol, whatever the length
// of the match, and the matcher path decides it the same way.
func TestMatcherUnknownTypedRule(t *testing.T) {
	sets := map[string][]core.AutomatonRule{
		"with another rule": {
			{Type: bytescan.TokenTypeUnknown, Rule: core.Literal("ab")},
			{Type: "B", Rule: core.Literal("b")},
		},
		"alone": {
			{Type: bytescan.TokenTypeUnknown, Rule: core.Literal("ab")},
		},
		"after a longer rule": {
			{Type: "ABC", Rule: core.Literal("abc")},
			{Type: bytescan.TokenTypeUnknown, Rule: core.RuneRun(core.RuneSet("ab"))},
		},
	}
	for name, set := range sets {
		register(t, set)
		for _, in := range []string{"ab", "abab", "abc", "aabbx", "b", ""} {
			vm, gen := pair(t, set, func() io.Reader { return strings.NewReader(in) })
			requireSame(t, fmt.Sprintf("%s: %q", name, in), lexAll(vm.NextLookahead), lexAll(gen.NextLookahead))
		}
	}

	vm, _ := pair(t, sets["with another rule"], func() io.Reader { return strings.NewReader("ab") })
	out := lexAll(vm.NextLookahead)
	require.Len(t, out, 2)
	assert.Equal(t, "a", out[0].text)
	assert.Equal(t, bytescan.TokenType("B"), out[1].typ)
}
