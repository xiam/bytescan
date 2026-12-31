// Package scanbridge is the bridge between package exp/matcher and the
// scanner for the matcher path (docs/specs/production-mode.md, "The matcher
// path"). The registry of generated matchers, the choice of a path and the
// switch that forces the VM stay in the root package, beside the hot path.
// The root package sets the functions of this package from its init function,
// and exp/matcher calls them. So no stable package exports a name of the
// generated path, and none imports exp/matcher.
//
// The package imports nothing, because the root package imports it. A
// scanner is passed as any for the same reason.
//
// The functions are set once, before the init function of any package that
// imports exp/matcher runs: exp/matcher imports the root package, and Go runs
// the init functions of a package after those of its imports.
package scanbridge

// MatcherTables holds the immutable decoded tables of a registered generated
// matcher, shared with exp/lean without exporting them from the root package.
type MatcherTables struct {
	Class   [256]uint8
	Classes int
	Next    []int32
	Accept  []int32
	Alive   []bool
}

var (
	// Register registers a generated matcher: the root package's
	// registerMatcher, behind matcher.Register.
	Register func(fingerprint, tables string)

	// UseVM sets the switch that forces the VM, and returns the setting
	// before the call: the root package's useVM, behind matcher.UseVM.
	UseVM func(on bool) (was bool)

	// UsesMatcher reports whether a *bytescan.Scanner decides its tokens
	// with a generated matcher: the root package's usesMatcher, behind
	// matcher.InUse.
	UsesMatcher func(scanner any) bool

	// LookupMatcher returns the registered matcher tables for the given rule
	// set (token types and bytescan.Rule values in registration order), or nil
	// when the VM is forced, no matcher is registered, or the set has no
	// fingerprint.
	LookupMatcher func(types []string, rules []any) *MatcherTables

	// ForceVM pins a *bytescan.Scanner to the VM regardless of the global
	// UseVM switch.
	ForceVM func(scanner any)
)
