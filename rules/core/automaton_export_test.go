package core

import (
	"encoding/hex"
	"errors"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/internal/fingerprint"
)

// This file gives the external tests of this package access to the combined
// automaton of a rule set (automaton.go). It is compiled only into the tests.

// AutomatonBudget is the budget of states of a combined automaton.
const AutomatonBudget = maxAutomatonStates

// AutomatonRule is one rule of a rule set, with its token type.
type AutomatonRule struct {
	Type bytescan.TokenType
	Rule bytescan.Rule
}

// Automaton is the combined automaton of a rule set.
type Automaton struct {
	a *automaton
}

// BuildAutomaton builds the combined automaton of rules, in the order of
// registration, with at most budget states.
func BuildAutomaton(rules []AutomatonRule, budget int) (*Automaton, error) {
	set := make([]automatonRule, len(rules))
	for i, r := range rules {
		set[i] = automatonRule{typ: r.Type, rule: r.Rule}
	}
	a, err := buildAutomaton(set, budget)
	if err != nil {
		return nil, err
	}
	return &Automaton{a: a}, nil
}

// AutomatonRefusal returns the rule, from 0, and the reason of a refusal of
// BuildAutomaton. ok is false when err is not one.
func AutomatonRefusal(err error) (rule int, reason string, ok bool) {
	var e *automatonError
	if !errors.As(err, &e) {
		return 0, "", false
	}
	return e.index, e.reason, true
}

// Step returns the state after the byte b in the state st. The start state
// is 0.
func (a *Automaton) Step(st int32, b byte) int32 { return a.a.step(st, b) }

// Accept returns the first registered rule, from 0, that accepts in the
// state st, or -1.
func (a *Automaton) Accept(st int32) int { return int(a.a.accept[st]) }

// Alive reports whether a rule can read another byte in the state st.
func (a *Automaton) Alive(st int32) bool { return a.a.alive[st] }

// Size returns the number of states, of byte classes, and of states of the
// product before minimization.
func (a *Automaton) Size() (states, classes, built int) {
	return a.a.states(), a.a.classes, a.a.built
}

// Encode returns the tables of the automaton as generated code passes them to
// matcher.Register.
func (a *Automaton) Encode() string { return a.a.encode() }

// CodeFormatVersion is the version of the format of the generated code.
const CodeFormatVersion uint64 = codeFormatVersion

// Fingerprint returns the fingerprint of rules, in the order of
// registration, as matcher.Register takes it: 64 lowercase hexadecimal
// digits. ok is false when the set has none.
func Fingerprint(rules []AutomatonRule) (sum string, ok bool) {
	set := make([]fingerprint.Rule, len(rules))
	for i, r := range rules {
		set[i] = fingerprint.Rule{Type: string(r.Type), Start: r.Rule}
	}
	s, ok := fingerprintOf(set)
	if !ok {
		return "", false
	}
	return hex.EncodeToString(s[:]), true
}
