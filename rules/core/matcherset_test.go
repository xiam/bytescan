package core_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/rules/core"
)

// The tests of the rule sets of generated code (matcherset.go). Package
// exp/matcher/gen tests the files that it writes from them.

// matcherSet returns the rule set rules under name, as a matcher.Set.
func matcherSet(name string, rules []core.AutomatonRule) matcher.Set {
	set := matcher.Set{Name: name}
	for _, r := range rules {
		set.Rules = append(set.Rules, matcher.Rule{Type: r.Type, Rule: r.Rule})
	}
	return set
}

// TestMatcherSetEncode checks that Encode gives the fingerprint and the tables
// that a scanner looks up and decodes, the same each time, and for a rule set
// built again from the same constructors.
func TestMatcherSetEncode(t *testing.T) {
	for _, set := range autoSets() {
		t.Run(set.name, func(t *testing.T) {
			wantFP, wantTables := encoded(t, set.rules)

			fp, tables, err := matcherSet(set.name, set.rules).Encode()
			require.NoError(t, err)
			assert.Equal(t, wantFP, fp)
			assert.Equal(t, wantTables, tables)

			again, _ := autoSetNamed(set.name)
			fp, tables, err = matcherSet(set.name, again.rules).Encode()
			require.NoError(t, err)
			assert.Equal(t, wantFP, fp, "a set built again has another fingerprint")
			assert.Equal(t, wantTables, tables, "a set built again has other tables")
		})
	}
}

// autoSetNamed returns a new copy of the set of autoSets named name.
func autoSetNamed(name string) (autoSet, bool) {
	for _, set := range autoSets() {
		if set.name == name {
			return set, true
		}
	}
	return autoSet{}, false
}

// TestMatcherSetEncodeRefusals checks that Encode refuses a rule set that a
// scanner never registers or that the generator does not cover, with an error
// that names the set and the rule.
func TestMatcherSetEncodeRefusals(t *testing.T) {
	ok := matcher.Rule{Type: "OK", Rule: core.Literal("ok")}
	for _, c := range []struct {
		name  string
		rules []matcher.Rule
		want  string
	}{
		{"no rule", nil, `core: rule set "s": it has no rule`},
		{"no token type", []matcher.Rule{ok, {Rule: core.Literal("x")}}, `core: rule set "s": rule 2 has no token type`},
		{"a repeated token type", []matcher.Rule{ok, ok}, `core: rule set "s": rule 2 (OK) repeats a token type`},
		{"a nil rule", []matcher.Rule{ok, {Type: "NIL"}}, `rule set "s": core: rule 2 (NIL) is not covered by the generator: the rule is nil`},
		{
			"a hand-written rule",
			[]matcher.Rule{ok, {Type: "X", Rule: handWritten}},
			`rule set "s": core: rule 2 (X) is not covered by the generator: it is not a rule that rules/core built`,
		},
		{
			"a lookahead",
			[]matcher.Rule{{Type: "IF", Rule: core.Keyword("if", core.ASCIILetter)}, ok},
			`rule set "s": core: rule 1 (IF) is not covered by the generator: it has a lookahead`,
		},
		{
			"over the budget",
			[]matcher.Rule{ok, {Type: "XS", Rule: core.RuneRunMax(core.RuneSet("x"), core.AutomatonBudget)}},
			`rule set "s": core: rule 2 (XS) is not covered by the generator: the rule alone needs more than`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			fp, tables, err := matcher.Set{Name: "s", Rules: c.rules}.Encode()
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)
			assert.Empty(t, fp)
			assert.Empty(t, tables)
		})
	}
}
