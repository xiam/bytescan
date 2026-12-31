package core

import (
	"encoding/hex"
	"fmt"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/internal/corebridge"
	"github.com/xiam/bytescan/internal/fingerprint"
)

// The rule sets of generated code (docs/specs/production-mode.md, "Generated
// code and the fingerprint"). Package exp/matcher names a rule set
// (matcher.Set) and encodes it with encodeSet, through package
// internal/corebridge. This package exports no name of the generated path.

func init() {
	corebridge.Encode = encodeSet
	corebridge.EncodeUTF8 = encodeSetUTF8
}

// encodeSet returns the fingerprint of the rule set named name, as 64
// lowercase hexadecimal digits, and the encoded tables of its combined
// automaton: the two arguments of matcher.Register. The same rules give the
// same two strings, byte for byte. It returns an error when the generator does
// not cover the set: a rule that this package did not build, a lookahead, or
// an automaton over the budget of states. The error names the set, and the
// rule when one rule is the reason.
func encodeSet(name string, rules []corebridge.Rule) (fingerprint, tables string, err error) {
	a, sum, err := buildSet(name, rules, false)
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(sum[:]), a.encode(), nil
}

// encodeSetUTF8 is encodeSet for UTF-8 mode.
func encodeSetUTF8(name string, rules []corebridge.Rule) (fingerprint, tables string, err error) {
	a, sum, err := buildSet(name, rules, true)
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(sum[:]), a.encodeVersion(codeFormatVersionUTF8), nil
}

// buildSet returns the combined automaton of the rule set named name and the
// fingerprint of its rules, or the error of encodeSet.
func buildSet(name string, rules []corebridge.Rule, utf8Mode bool) (*automaton, fingerprint.Sum, error) {
	if len(rules) == 0 {
		return nil, fingerprint.Sum{}, fmt.Errorf("core: rule set %q: it has no rule", name)
	}

	autoRules := make([]automatonRule, len(rules))
	fpRules := make([]fingerprint.Rule, len(rules))
	seen := map[bytescan.TokenType]bool{}
	for i, r := range rules {
		// The refusals of AddRule: a scanner never registers such a set.
		switch {
		case r.Type == "":
			return nil, fingerprint.Sum{}, fmt.Errorf("core: rule set %q: rule %d has no token type", name, i+1)
		case seen[r.Type]:
			return nil, fingerprint.Sum{}, fmt.Errorf("core: rule set %q: rule %d (%s) repeats a token type", name, i+1, r.Type)
		}
		seen[r.Type] = true

		autoRules[i] = automatonRule{typ: r.Type, rule: r.Rule}
		fpRules[i] = fingerprint.Rule{Type: string(r.Type), Start: r.Rule}
	}

	var (
		a   *automaton
		err error
	)
	if utf8Mode {
		a, err = buildAutomatonUTF8(autoRules, maxAutomatonStates)
	} else {
		a, err = buildAutomaton(autoRules, maxAutomatonStates)
	}
	if err != nil {
		return nil, fingerprint.Sum{}, fmt.Errorf("rule set %q: %w", name, err)
	}

	// Every rule that the generator covers has a fingerprint, so this
	// refusal guards the agreement of the two.
	var (
		sum fingerprint.Sum
		ok  bool
	)
	if utf8Mode {
		sum, ok = fingerprintOfUTF8(fpRules)
	} else {
		sum, ok = fingerprintOf(fpRules)
	}
	if !ok {
		return nil, fingerprint.Sum{}, fmt.Errorf("core: rule set %q has no fingerprint", name)
	}
	return a, sum, nil
}
