# Generated code: a faster scanner for core rules

> **Experimental and optional.** Generated code and its package
> [`exp/matcher`](../../exp/matcher) may change or be removed in any release,
> and the compatibility promise of bytescan does not cover them. You do not
> need them: your rules and the VM are the reference, and a scanner without
> generated code gives the same tokens.

A scanner calls each of its rules for each character it reads. When every
rule of a scanner is built from [`rules/core`](../../rules/core), bytescan
can turn the whole rule set into one automaton before your program runs, and
write it as Go code. A scanner with that code steps the automaton once for
each byte instead. You write your rules as before, and your scanners give
the same tokens. Only the speed changes. This page shows how to generate the
code, what to commit, and how to turn it off. The contract is in
[specs/production-mode.md](../specs/production-mode.md).

## When a scanner uses it

A scanner uses the generated code of its rule set when all of these hold:

- it reads bytes: `bytesource.NewCursor` or `cursor.NewByteReader`;
- every rule is a `rules/core` rule without lookahead (`FollowedBy`,
  `NotFollowedBy`, `Keyword`, `Keywords`);
- its rules, their token types and their order are those that the code was
  generated from.

Otherwise the scanner uses the rules, as before. It is slower, never wrong.
`matcher.InUse(sc)` tells which way a scanner goes, so a test can require the
generated code.

## Generate it

Name the rule set of each scanner in a function of your package, and add a
`//go:generate` line that runs a small program. The case `markup` of this
module's benchmark harness does it for its three scanners, in
[`internal/bench/markup.go`](../../internal/bench/markup.go):

```go
//go:generate go run ./cmd/markupmatchers

// MarkupMatcherSets returns the rule sets of the three scanners of markup,
// named, in the order of the generated file.
func MarkupMatcherSets() []matcher.Set {
	inline, tag, value := markupScanners()
	return []matcher.Set{
		{Name: "inline", Rules: matcherRules(inline)},
		{Name: "tag", Rules: matcherRules(tag)},
		{Name: "value", Rules: matcherRules(value)},
	}
}
```

Each `matcher.Set` lists the rules of one scanner with their token types
(`matcher.Rule`), in the order in which the scanner adds them. Your package
imports `github.com/xiam/bytescan/exp/matcher` for it. The program imports
`github.com/xiam/bytescan/exp/matcher/gen`, and only the program does. It
is
[`internal/bench/cmd/markupmatchers`](../../internal/bench/cmd/markupmatchers/main.go):

```go
func main() {
	f := gen.File{
		Package:  "bench",
		Path:     "matchers_gen.go",
		Command:  "go generate ./internal/bench",
		SetsFunc: "MarkupMatcherSets",
		Sets:     bench.MarkupMatcherSets(),
	}
	if err := f.Write(); err != nil {
		log.Fatal(err)
	}
}
```

Put your package name, your file, your command and your function in place of
these. Then run `go generate` on your package. A rule that the generator does
not cover makes `Write` fail with the name of the rule and the reason, and
nothing is written.

## Commit both files

`Write` writes two files, and you commit both:

- **`matchers_gen.go`** registers the generated code of each rule set when
  the program starts. Its header says what it is, how to write it again, and
  which rule sets it holds. Users of your package build it with `go build`;
  they never run the generator.
- **`matchers_gen_test.go`** checks the generated file against your rules.
  For each rule set it builds the code again from the function that
  `SetsFunc` names and compares it byte for byte. It checks that a scanner of
  those rules uses the code, and it lexes inputs that reach every state of
  the automaton with both ways and compares every token.

When you change a rule and forget to generate again, the scanners of that
rule set use the rules: slower, still correct. The test fails and names the
command that writes the files again, so CI catches it.

## Turn it off

- **For a whole program,** build with the tag `bytescan_vm`:
  `go build -tags bytescan_vm ./...`. Both ways stay compiled.
- **At run time,** call `matcher.UseVM(true)`. The scanners that you build
  after the call use the rules. It returns the setting before the call, so a
  test can put it back.

## The rules are the reference

The rules decide what a token is. The generated code is another form of
them, held to give the same tokens, the same offsets and the same lengths.
If the two ever differ, the generated code is wrong. To check whether a
problem comes from it, turn it off and run again.
