// Package fingerprint is the bridge between the scanner and package
// rules/core for the fingerprint of a rule set (docs/specs/production-mode.md,
// "Generated code and the fingerprint"). The root package cannot import
// rules/core, because rules/core imports it. So rules/core registers the
// function that computes a fingerprint here, from its init function, and the
// scanner asks this package for the fingerprint of its rules.
//
// The package imports only the standard library, and it adds no exported name
// to a public package. A program that does not import rules/core registers
// nothing, and then no rule set has a fingerprint.
//
// The fingerprint never calls a rule that rules/core did not build: such a
// rule is not shown a symbol that the VM never produces
// (docs/specs/table-compiler.md, "The public API"). A set with such a rule has
// no fingerprint, and its scanner uses the VM.
package fingerprint

import "sync/atomic"

// Size is the size of a fingerprint in bytes.
const Size = 32

// Sum is the fingerprint of a rule set.
type Sum [Size]byte

// Rule is one rule of a rule set, as the scanner registered it.
type Rule struct {
	// Type is the token type of the rule, as a string.
	Type string

	// Start is the start state of the rule: a bytescan.Rule, which this
	// package cannot name.
	Start any
}

// Func computes the fingerprint of the rule set rules, in the order of
// registration. ok is false when the set has no fingerprint.
type Func func(rules []Rule) (sum Sum, ok bool)

// hook is the function that rules/core registered, or nil.
var (
	hook     atomic.Pointer[Func]
	hookUTF8 atomic.Pointer[Func]
)

// Register sets the function that computes a fingerprint, and returns the
// function that it replaces, or nil. Package rules/core calls it from its init
// function; a test that counts the fingerprints puts the previous function
// back.
func Register(f Func) (previous Func) {
	if p := hook.Swap(&f); p != nil {
		return *p
	}
	return nil
}

// RegisterUTF8 sets the function that computes a UTF-8 fingerprint, and returns
// the function that it replaces, or nil.
func RegisterUTF8(f Func) (previous Func) {
	if p := hookUTF8.Swap(&f); p != nil {
		return *p
	}
	return nil
}

// Of returns the fingerprint of the rule set rules, in the order of
// registration. ok is false when the set has none: when it is empty, when
// rules/core is not in the program, or when the fingerprint cannot describe
// one of its rules exactly. A set with no fingerprint is not covered by the
// generator, and its scanner uses the VM. A set with a fingerprint is covered
// when generated code with that fingerprint exists.
func Of(rules []Rule) (sum Sum, ok bool) {
	f := hook.Load()
	if f == nil || len(rules) == 0 {
		return Sum{}, false
	}
	return (*f)(rules)
}

// OfUTF8 returns the UTF-8 fingerprint of the rule set rules, in the order of
// registration, where classes enter by their full Unicode scalar sets.
func OfUTF8(rules []Rule) (sum Sum, ok bool) {
	f := hookUTF8.Load()
	if f == nil || len(rules) == 0 {
		return Sum{}, false
	}
	return (*f)(rules)
}

// format is the version of the format of generated code that rules/core
// writes, plus one, or 0 when rules/core did not register it.
var (
	format     atomic.Uint64
	formatUTF8 atomic.Uint64
)

// RegisterFormat sets the version of the format of generated code: the
// version that the encoding of a generated matcher starts with (package
// internal/tables), and that enters every fingerprint. Package rules/core
// calls it from its init function, with codeFormatVersion.
func RegisterFormat(version uint64) {
	format.Store(version + 1)
}

// RegisterFormatUTF8 sets the format version for UTF-8-lowered matchers.
func RegisterFormatUTF8(version uint64) {
	formatUTF8.Store(version + 1)
}

// Format returns the version that rules/core registered. ok is false when
// rules/core is not in the program: then no rule set has a fingerprint, and
// no generated matcher can be used.
func Format() (version uint64, ok bool) {
	v := format.Load()
	return v - 1, v != 0
}

// FormatUTF8 returns the UTF-8 format version that rules/core registered.
func FormatUTF8() (version uint64, ok bool) {
	v := formatUTF8.Load()
	return v - 1, v != 0
}
