package bench

import (
	"bytes"
	"strings"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/internal/bench/markupset"
	"github.com/xiam/bytescan/rules/core"
)

// The cold cases measure the first use of a rule set on a short input: the
// rule set is built anew for every run (Case.rules), and a run lexes one
// short input once. So every run pays what a rule does at its first symbol,
// such as the build of the table of a pure core rule
// (docs/specs/table-compiler.md, "The cost"), which the long reference cases
// spread over megabytes. They are not reference cases of
// docs/specs/measurement.md: a comparison names them in -cases, and the
// default run of the harness does not run them.

// coldCases returns the cold cases: the json rule set, whose pure core rules
// fit the build budget of a table; a pure core rule set over that budget,
// which keeps the engine; and the scanners of markup on a byte cursor, with
// and without a generated matcher for their rule sets.
//
// The last four measure the choice of the matcher path
// (docs/specs/production-mode.md, "The matcher path"). A scanner on a byte
// cursor computes the fingerprint of its rule set and looks it up in the
// registry when it builds its rules, at its first token, unless no matcher is
// registered in the program. coldmarkup finds the generated matchers of
// markup (matchers_gen.go) and lexes with them. coldmiss finds none, because
// each of its rule sets has one rule more, and lexes with the VM, so it pays
// for the fingerprint and the lookup and gains nothing. Its rule values are
// new, so it computes the part of every rule.
//
// coldreuse is coldmiss with rule values that the scanners of an earlier run
// of the same process already used, as a program that keeps its rules and
// builds new scanners does: its fingerprints combine the parts of those
// rules. coldempty is coldmarkup in a program that registers no matcher: the
// test binary of package markupset, which a comparison builds for it
// (Case.pkg).
func coldCases() []Case {
	return []Case{
		{
			name:      "coldjson",
			ruleSet:   "the rule set of the case json, built anew for every run",
			source:    "one short JSON object of 64 bytes",
			rules:     jsonRules,
			newCursor: textCursor,
			input:     coldJSONInput,
		},
		{
			name:      "coldbudget",
			ruleSet:   "(?:a|b)*a(?:a|b){14}, a pure core rule over the build budget, and a run of spaces, built anew for every run",
			source:    "64 bytes of `ab` words and spaces",
			rules:     overBudgetRules,
			newCursor: textCursor,
			input:     coldBudgetInput,
		},
		{
			name:      "coldmarkup",
			ruleSet:   "the three scanners of the case markup on a byte cursor, which have generated matchers, built anew for every run",
			source:    "one short Markdown-like line of 64 bytes that reaches the three scanners",
			rules:     markupRules,
			newCursor: bytesource.NewCursor,
			drive:     markupDriver,
			input:     coldMarkupInput,
		},
		{
			name:      "coldmiss",
			ruleSet:   "the three scanners of coldmarkup, each with one rule more, so no generated matcher fits, built anew for every run",
			source:    "the input of coldmarkup",
			rules:     missRules,
			newCursor: bytesource.NewCursor,
			drive:     missDriver,
			input:     coldMarkupInput,
		},
		{
			name:      "coldreuse",
			ruleSet:   "the three scanners of coldmiss, built anew for every run over rule values that the scanners of a run before the interval used",
			source:    "the input of coldmarkup",
			rules:     missRules,
			newCursor: bytesource.NewCursor,
			drive:     reuseDriver,
			input:     coldMarkupInput,
		},
		{
			name:      "coldempty",
			ruleSet:   "the three scanners of coldmarkup, built anew for every run, in a program that registers no generated matcher",
			source:    "the input of coldmarkup",
			rules:     markupRules,
			newCursor: bytesource.NewCursor,
			input:     coldMarkupInput,
			pkg:       "internal/bench/markupset",
		},
	}
}

// coldMarkupInput returns the input of the cold cases of markup
// (markupset.ColdInput).
func coldMarkupInput() ([]byte, error) {
	return markupset.ColdInput(), nil
}

// missRule returns the rule that coldmiss adds after the last rule of each
// scanner of markup. It changes the fingerprint of the set and no token of
// the input, which has no NUL byte.
func missRule() rule { return rule{"MISS", core.Literal("\x00\x00")} }

// missRules returns the rules of the three scanners of coldmiss in one list.
// The report uses it only to count the rules.
func missRules() []rule {
	inline, tag, value := markupScanners()
	all := append(append(inline, tag...), value...)
	return append(all, missRule(), missRule(), missRule())
}

// missDriver is markupDriver with missRule after the rules of each scanner.
func missDriver(cur *cursor.Reader) (bytescan.Source, []*bytescan.Scanner) {
	return markupDriverOf(cur, withMissRule)
}

// withMissRule returns rules with missRule after them.
func withMissRule(rules []rule) []rule { return append(rules, missRule()) }

// reuseDriver is missDriver over rule values that the scanners of a first
// driver have used: it lexes the input of coldmarkup with them, then returns
// a second driver on cur over the same rule values. The harness calls it
// before the interval, so only the second driver is measured.
func reuseDriver(cur *cursor.Reader) (bytescan.Source, []*bytescan.Scanner) {
	inline, tag, value := markupScanners()
	sets := [][]markupset.Rule{
		toMarkupset(withMissRule(inline)),
		toMarkupset(withMissRule(tag)),
		toMarkupset(withMissRule(value)),
	}

	// The first driver lexes the whole input, so that its scanners choose
	// their path and its rules build their first-use tables.
	warm := bytesource.NewCursor(bytes.NewReader(markupset.ColdInput()))
	first, _ := markupset.Driver(warm, sets[0], sets[1], sets[2])
	for {
		if _, err := first.Next(); err != nil {
			break
		}
	}

	return markupset.Driver(cur, sets[0], sets[1], sets[2])
}

// coldJSONInput returns the input of coldjson: one JSON object of 64 bytes
// with every token class of the json rule set.
func coldJSONInput() ([]byte, error) {
	return []byte(`{"id": 12, "name": "x\"y", "ok": true, "v": [1.5e3, -25, null]}` + "\n"), nil
}

// coldBudgetInput returns the input of coldbudget: words of the rule OVER,
// each longer than 15 runes, separated by spaces, 64 bytes.
func coldBudgetInput() ([]byte, error) {
	word := strings.Repeat("ab", 10)
	return []byte(strings.Repeat(word+" ", 3) + "b"), nil
}

// overBudgetRules is the rule set of coldbudget. The rule OVER must remember
// the last 15 runes, so a deterministic automaton of it has 2^15 states.
func overBudgetRules() []rule {
	ab := core.Rune(core.RuneSet("ab"))
	over := core.Sequence(core.ZeroOrMore(ab), core.Literal("a"), core.Repeat(ab, 14, 14))
	return []rule{
		{"OVER", over},
		{"AB", core.RuneRun(core.RuneSet("ab"))},
		{"SPACE", core.RuneRun(core.RuneSet(" "))},
	}
}
