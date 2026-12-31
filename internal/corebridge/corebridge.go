// Package corebridge is the bridge between package exp/matcher and package
// rules/core for the generated code (docs/specs/production-mode.md, "Generated
// code and the fingerprint"). The automaton builder, its encoder and the
// fingerprint stay in rules/core. Package rules/core sets Encode from its init
// function, and exp/matcher calls it. So rules/core exports no name of the
// generated path, and does not import exp/matcher.
//
// Encode is set once, before the init function of any package that imports
// exp/matcher runs: exp/matcher imports rules/core, and Go runs the init
// functions of a package after those of its imports.
package corebridge

import "github.com/xiam/bytescan"

// Rule is one rule of a rule set: a token type and its rule, as a scanner
// registers them with AddRule.
type Rule struct {
	Type bytescan.TokenType
	Rule bytescan.Rule
}

// Encode returns the fingerprint of the rule set named name, whose rules are
// in the order of registration, as 64 lowercase hexadecimal digits, and the
// encoded tables of its combined automaton. It returns an error when the
// generator does not cover the set. It is the encoder of rules/core, behind
// matcher.Set.Encode.
var Encode func(name string, rules []Rule) (fingerprint, tables string, err error)

// EncodeUTF8 is Encode for UTF-8 mode, where Unicode classes and literals are
// lowered to UTF-8 byte sequences and fingerprinted over all Unicode scalars.
var EncodeUTF8 func(name string, rules []Rule) (fingerprint, tables string, err error)
