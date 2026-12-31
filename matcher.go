package bytescan

import (
	"encoding/hex"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/xiam/bytescan/internal/fingerprint"
	"github.com/xiam/bytescan/internal/scanbridge"
	"github.com/xiam/bytescan/internal/tables"
)

// The matcher path of the production mode (docs/specs/production-mode.md, "The
// matcher path"). Generated code registers the combined automaton of a rule
// set under the fingerprint of that set. A scanner whose rules have that
// fingerprint, and whose cursor reads bytes, steps the automaton once for each
// symbol in place of the calls of its rules. The tokens are those of the VM.

// matcher is the generated matcher of one rule set: its combined automaton over
// bytes, decoded from the tables that registerMatcher received. It is
// immutable, and any number of scanners read it.
//
// State 0 is the start state, before the first byte of a token. A scanner steps
// the automaton once for each byte, remembers the last state that accepts, and
// decides the token at the first state where no rule can read on, or at the end
// of input. That is when the VM decides it, and the token is the one that the
// VM gives.
type matcher struct {
	// class is the byte class of each byte value, and classes the number of
	// classes.
	class   [tables.Bytes]uint8
	classes int

	// next is the state after each class in each state: next[st*classes + c].
	next []int32

	// accept is, for each state, the index in the rule set of the first
	// registered rule that matches the bytes read up to that state, or -1.
	accept []int32

	// alive tells, for each state, whether a rule can read another byte.
	alive []bool

	// maxRule is the largest rule index of accept, or -1. A scanner uses the
	// matcher only when it has more rules than that.
	maxRule int32
}

// step returns the state after the byte b in the state st.
func (m *matcher) step(st int32, b byte) int32 {
	return m.next[int(st)*m.classes+int(m.class[b])]
}

// The registry of the generated matchers, by the fingerprint of their rule
// set.
var (
	matchersMu sync.RWMutex
	matchers   = map[fingerprint.Sum]*matcher{}

	// anyMatcher is set once a raw-byte matcher is in the registry, and
	// anyUTF8Matcher once a UTF-8 matcher is registered. Until then a scanner
	// of that mode chooses the VM without a fingerprint, without a lock and
	// without an allocation.
	anyMatcher     atomic.Bool
	anyUTF8Matcher atomic.Bool
)

// registerMatcher registers the generated matcher of the rule set whose
// fingerprint is fingerprint, written as 64 lowercase hexadecimal digits.
// tables is the encoded automaton of the set. Package exp/matcher calls it as
// matcher.Register, through package internal/scanbridge, and documents it. It
// panics when the fingerprint is malformed, or when tables in the current
// format do not describe an automaton. The first registration of a
// fingerprint is kept.
func registerMatcher(fingerprint string, tables string) {
	sum, err := parseFingerprint(fingerprint)
	if err != nil {
		panic(fmt.Sprintf("bytescan: matcher.Register: %v", err))
	}

	m, isUTF8, err := decodeMatcher(tables)
	if err != nil {
		panic(fmt.Sprintf("bytescan: matcher.Register %s: %v", fingerprint, err))
	}
	if m == nil {
		// Tables of another format: the scanners of the set use the VM.
		return
	}

	matchersMu.Lock()
	defer matchersMu.Unlock()
	if _, ok := matchers[sum]; !ok {
		matchers[sum] = m
	}
	if isUTF8 {
		anyUTF8Matcher.Store(true)
	} else {
		anyMatcher.Store(true)
	}
}

// parseFingerprint decodes a fingerprint written as lowercase hexadecimal
// digits.
func parseFingerprint(s string) (fingerprint.Sum, error) {
	var sum fingerprint.Sum
	if len(s) != 2*len(sum) {
		return sum, fmt.Errorf("the fingerprint %q has %d characters, want %d", s, len(s), 2*len(sum))
	}
	if _, err := hex.Decode(sum[:], []byte(s)); err != nil {
		return sum, fmt.Errorf("the fingerprint %q: %w", s, err)
	}
	if hex.EncodeToString(sum[:]) != s {
		return sum, fmt.Errorf("the fingerprint %q is not lowercase", s)
	}
	return sum, nil
}

// decodeMatcher decodes the encoded tables s (package internal/tables). It
// returns nil and no error when s is in another format than the one that
// rules/core writes (fingerprint.Format), or when rules/core did not register
// its format.
func decodeMatcher(s string) (*matcher, bool, error) {
	version, ok := tables.Version(s)
	if !ok {
		return nil, false, fmt.Errorf("the tables have no format version")
	}

	current, linked := fingerprint.Format()
	currentUTF8, linkedUTF8 := fingerprint.FormatUTF8()
	var isUTF8 bool
	switch {
	case linked && version == current:
		isUTF8 = false
	case linkedUTF8 && version == currentUTF8:
		isUTF8 = true
	default:
		return nil, false, nil
	}

	t, err := tables.Decode(s, version)
	if err != nil {
		return nil, false, err
	}

	maxRule := int32(-1)
	for _, rule := range t.Accept {
		maxRule = max(maxRule, rule)
	}

	return &matcher{
		class:   t.Class,
		classes: t.Classes(),
		next:    t.Next,
		accept:  t.Accept,
		alive:   t.Alive,
		maxRule: maxRule,
	}, isUTF8, nil
}

// lookupMatcher returns the matcher registered for the rule set rules, in the
// order of registration, or nil. It computes the fingerprint of the set
// (package internal/fingerprint), which a set has only when package rules/core
// built all its rules.
func lookupMatcher(rules []TokenType, ruleMap map[TokenType]Rule, utf8Mode bool) *matcher {
	set := make([]fingerprint.Rule, len(rules))
	for i, typ := range rules {
		set[i] = fingerprint.Rule{Type: string(typ), Start: ruleMap[typ]}
	}

	var (
		sum fingerprint.Sum
		ok  bool
	)
	if utf8Mode {
		sum, ok = fingerprint.OfUTF8(set)
	} else {
		sum, ok = fingerprint.Of(set)
	}
	if !ok {
		return nil
	}
	return registeredMatcher(sum, len(rules))
}

// registeredMatcher returns the matcher registered under sum, or nil. A matcher
// that names a rule beyond the n rules of the set is not returned: one
// fingerprint never describes two sets with different numbers of rules, so
// that matcher does not fit, and the VM is used.
func registeredMatcher(sum fingerprint.Sum, n int) *matcher {
	matchersMu.RLock()
	m := matchers[sum]
	matchersMu.RUnlock()

	if m == nil || int(m.maxRule) >= n {
		return nil
	}
	return m
}

// vmForced is the run-time switch that forces the VM. The build tag
// bytescan_vm sets it at the start of the program (vm_on.go, vm_off.go).
var vmForced atomic.Bool

func init() {
	vmForced.Store(vmByDefault)

	scanbridge.Register = registerMatcher
	scanbridge.UseVM = useVM
	scanbridge.UsesMatcher = func(scanner any) bool {
		return scanner.(*Scanner).usesMatcher()
	}
	scanbridge.LookupMatcher = lookupMatcherTables
	scanbridge.ForceVM = func(scanner any) {
		sc := scanner.(*Scanner)
		sc.mu.Lock()
		sc.forceVM = true
		sc.mu.Unlock()
	}
}

// lookupMatcherTables returns the registered matcher tables for types and rules
// in registration order, or nil when the VM is forced, no matcher is
// registered, or the set has no fingerprint.
func lookupMatcherTables(types []string, rules []any) *scanbridge.MatcherTables {
	if vmForced.Load() || !anyMatcher.Load() || len(types) == 0 || len(types) != len(rules) {
		return nil
	}
	set := make([]fingerprint.Rule, len(types))
	for i, typ := range types {
		r, ok := rules[i].(Rule)
		if !ok || r == nil {
			return nil
		}
		set[i] = fingerprint.Rule{Type: typ, Start: r}
	}
	sum, ok := fingerprint.Of(set)
	if !ok {
		return nil
	}
	m := registeredMatcher(sum, len(types))
	if m == nil {
		return nil
	}
	return &scanbridge.MatcherTables{
		Class:   m.class,
		Classes: m.classes,
		Next:    m.next,
		Accept:  m.accept,
		Alive:   m.alive,
	}
}

// useVM sets whether every scanner built after the call uses the VM, and
// returns the setting before the call. It is matcher.UseVM of package
// exp/matcher. A scanner keeps the path that it chose when it built its rules.
func useVM(on bool) (was bool) {
	return vmForced.Swap(on)
}

// usesMatcher reports whether sc decides its tokens with a generated matcher.
// It is matcher.InUse of package exp/matcher, whose comment says when a
// scanner uses one. A scanner chooses its path once, when it builds its rules:
// at its first token after a rule was added, or in this call.
func (sc *Scanner) usesMatcher() bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	p, err := sc.getProcessor()
	return err == nil && p.matcher != nil
}

// chooseMatcher returns the matcher that a processor of the rules of sc uses, or
// nil for the VM. The cheap conditions come first, so that a scanner that
// cannot use a matcher computes no fingerprint: one that the switch forces to
// the VM, one whose cursor does not read bytes, and any scanner of a program in
// which no matcher is registered. The byte mode of the cursor comes from the
// cursor itself (leanread.Reader.ByteMode), never from the input read so far:
// a cursor that the lean read path does not recognize, such as a Cursor of the
// caller, uses the VM.
func (sc *Scanner) chooseMatcher() (*matcher, bool) {
	if sc.forceVM || vmForced.Load() || sc.lean == nil {
		return nil, false
	}
	utf8Mode := !sc.lean.ByteMode()
	if utf8Mode {
		if !anyUTF8Matcher.Load() {
			return nil, false
		}
	} else {
		if !anyMatcher.Load() {
			return nil, false
		}
	}
	m := lookupMatcher(sc.rules, sc.rulesMap, utf8Mode)
	if m == nil {
		return nil, false
	}
	return m, utf8Mode
}
