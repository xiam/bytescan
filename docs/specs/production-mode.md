# Production mode

Part of the [core contract](core-contract.md). Statuses follow the
[status convention](core-contract.md#status-convention).

**Status: experimental. The matcher path and the in-memory lean path are
built; the stream lean path is not.**
The whole generated path is optional and experimental (owner decision,
2026-12-08): it may change or be removed in any release, and the
compatibility promise of bytescan does not cover it. Its exported names are
in the experimental packages `exp/matcher` (and its subpackage
`exp/matcher/gen`) and `exp/lean`, and no package of the stable API imports
them (`TestStableImports` in `exp/matcher`). Names and signatures in `exp/`
stay changeable. The rules and the VM
are the reference, and a program that never generates code gives the same
tokens. On 2026-12-06 the owner decided the direction that this page
describes; the [decision log](design-principles.md#owner-decisions) records
it. Each section says what is built. A statement marked **Current contract**
cites the test or the symbol that checks it. Every other statement is an
**Intended capability**, unless it is marked as an **Open design question**:
the lean path and a differential fuzz test that the generator writes. The owner decided the exported names of the matcher
path on 2026-12-07 and 2026-12-08; this page approves no other name, no
signature and no data structure. It states no measured number: the
measurements behind it are internal reports, which the release does not
export.

The [guide to generated code](../guides/generated-code.md) shows an author
how to generate, commit and turn off the code of this page.

## Contents

- [In short](#in-short)
- [The reference rule](#the-reference-rule)
- [The two paths](#the-two-paths)
- [When a scanner uses the VM](#when-a-scanner-uses-the-vm)
- [The generator](#the-generator)
- [Generated code and the fingerprint](#generated-code-and-the-fingerprint)
- [The matcher path](#the-matcher-path)
- [The lean path](#the-lean-path)
- [Turning it off](#turning-it-off)
- [The proof of equal tokens](#the-proof-of-equal-tokens)
- [The counters](#the-counters)
- [The design principles](#the-design-principles)
- [What a first version leaves out](#what-a-first-version-leaves-out)
- [Open questions](#open-questions)

## In short

A scanner decides each token by calling its rules, one call for each rule and
each symbol. That is the VM, and it stays as it is.

A rule set that is built only from `rules/core` is a finite automaton. The
**production mode** computes that automaton before the program runs and
writes it as Go source. A scanner that has generated code for its rule set
runs it in place of the calls of its rules. The tokens are the same. Only the
speed and the allocations change.

Rules stay written as they are today: composed from `rules/core`, in Go. The
generated code is another form of the same rules, not a second way to write
them.

There are two paths:

- **The matcher path** keeps the scanner API of today. A consumer changes
  nothing. **Current contract** (`matcher.Register`, `matcher.InUse`;
  `TestMatcherPathMatchesVM` in `rules/core`).
- **The lean path** is a smaller API for a consumer that scans forward and
  needs only the type, the offset and the length of a token. A consumer opts
  in to it. **Current contract** for a text in memory (`exp/lean`,
  `TestZeroAllocsGenerated`, `TestLeanEqualTokensByteMode`); the stream
  version is an **Intended capability**.

A scanner whose rule set has no generated code, or whose rules the generator
does not cover, uses the VM. So every scanner keeps working, and a rule set
that is not covered is slower, never wrong. **Current contract** for the
matcher path (see [When a scanner uses the VM](#when-a-scanner-uses-the-vm)).

## The reference rule

**The VM is the reference.** For a rule set and an input, the generated code
gives the tokens that the VM gives: the same types, the same byte offsets and
the same lengths, in the same order, with the same end of input. Where the
two differ, the generated code is wrong.

- The longest match wins, and among matches of the same length the rule
  registered first wins, as `rulesProcessor.pickBestMatch` decides on the
  VM.
- A position where no rule matches gives the unknown token of one symbol, as
  on the VM. A match of a rule registered with the type `UNKNOWN` gives it
  too, whatever the length of the match.
- The rule holds for every input, including input that ends inside a token.

**Current contract** for the matcher path: `TestProcessMatcher` (the root
package) checks each decision of a matcher step, and the tests of
[The proof of equal tokens](#the-proof-of-equal-tokens) compare the two
paths token by token. `TestMatcherUnknownTypedRule` (`rules/core`) checks the
type `UNKNOWN`.

## The two paths

| | The VM | The matcher path | The lean path |
| --- | --- | --- | --- |
| Who decides a token | the rules, one call for each rule and symbol | the generated automaton, one step for each symbol | the same automaton |
| What surrounds the decision | the scanner of today | the scanner of today | a loop over the bytes of a buffer |
| The API for a consumer | `Scanner` | `Scanner`, unchanged | a second, smaller API |
| The token | `*Token`, with its text and its span | the same | a value: type, byte offset, byte length |
| Lines and columns | in every token | in every token | on request |
| Input | any cursor, streams included | a byte cursor, streams included; any other cursor uses the VM | a text in memory, or a stream with a look-back window that is zero by default |
| Safe for several goroutines | yes | yes | no: one user |
| A consumer changes | — | nothing | a port to the smaller API |

**Current contract** for the matcher path column, as
[The matcher path](#the-matcher-path) cites it. The lean path column is an
**Intended capability**.

The matcher path came first. It gives its gain to every scanner whose rules
the generator covers, with no change to the consumer. The lean path comes
second. It removes the work around each token, and that work is the larger
part of the cost of small tokens.

## When a scanner uses the VM

**Current contract.** A scanner uses the VM, for all its tokens, when any of
these holds:

- it has no generated code: no matcher is registered under the fingerprint
  of its rule set (`TestMatcherNotRegistered`);
- its rule set differs from the one that the code was generated from, by a
  rule, by a token type or by the order of the rules (see
  [the fingerprint](#generated-code-and-the-fingerprint);
  `TestMatcherNotRegistered`, `TestMarkupMatchersStale` in `internal/bench`);
- one of its rules is not covered by the generator, so the set has no
  fingerprint (`TestFingerprintHandWrittenRule`, `TestFingerprintLookahead`
  in `rules/core`);
- it reads through a cursor that the generated code does not cover: a
  byte cursor without a raw-byte registration, a text cursor without a
  UTF-8 registration, or a caller-defined cursor (`TestMatcherEligibility`);
- the build or the program turns the production mode off (see
  [Turning it off](#turning-it-off); `TestUseVM`);
- the generated code was written in another format of the tables, by another
  version of bytescan (`TestMatcherOtherFormatIgnored`,
  `TestRegisterMatcherOtherFormat`).

The choice is made once, when the scanner builds its rules: at its first
token after a rule was added, or when it is asked which path it uses. It is
not made again for each token, and it is made again only after another rule
is added (`TestMatcherChoiceOnce`). A program asks a scanner which path it
uses with `matcher.InUse`, so that a test of the consumer can require the
generated path.

The cheap conditions come first (`Scanner.chooseMatcher`). These scanners
compute no fingerprint:

- a scanner that does not read a byte cursor;
- a scanner that the switch keeps on the VM;
- any scanner of a program in which no matcher is registered: a program that
  never ran the generator. This check takes no lock and allocates nothing
  (`TestChooseMatcherEmptyRegistry`).

Once a matcher is registered, a scanner on a byte cursor computes the
fingerprint of its rule set when it builds its rules, and looks it up in the
registry (`lookupMatcher`). That is work that the VM does not do. The parts
of a rule are computed once, so a scanner whose rule values an earlier
scanner used only combines them (see
[Generated code and the fingerprint](#generated-code-and-the-fingerprint)).
A scanner whose rule values are new computes their parts. That cost
remains: it applies only to a program that registers generated code and
builds new rule values for each scanner, and the owner accepted it on
2026-12-08. An internal report measures both.

## The generator

**Current contract** (`matcher.Set.Encode`, package `exp/matcher/gen`):

- **Its input** is a rule set: the rules of one scanner, in the order of
  registration, with their token types (`matcher.Set`). Every
  `rules/core` rule carries its structure as data, and the generator reads
  that. It does not read Go source.
- **Its output** is one combined automaton for the set. A state stands for
  what every rule of the set can still match. Each state records the first
  registered rule that accepts there, and whether any rule can read on
  (`TestAutomatonMatchesVM`).
- **It works before the program runs,** so it has no time budget of a first
  token. It minimizes the automaton (`TestAutomatonSize`).
- **It refuses a rule set that it does not cover,** with a message that names
  the rule and the reason. It never writes code for a part of a rule set
  (`TestAutomatonRefusals`, `TestMatcherSetEncodeRefusals`,
  `TestFileRefusals` in `exp/matcher/gen`).
- **It has a budget of states** (`maxAutomatonStates`). A rule set whose
  automaton is larger than the budget is refused, and its scanner uses the
  VM. A counted repetition costs one state for each count, so a large count
  can reach the budget (`TestAutomatonRefusals`).

The generator covers a rule set when every rule is a pure core rule: built
only from `rules/core`, with no lookahead (`FollowedBy`, `NotFollowedBy`,
`Keyword`, `Keywords`), and read through a byte cursor. A rule that
`rules/core` did not build is not covered. **Current contract**
(`TestAutomatonRefusals`, `TestMatcherEligibility`).

## Generated code and the fingerprint

**Current contract**, except where a statement says otherwise.

- **Generated code is committed** in the package that defines the rules, and
  `go generate` writes it: a small program fills a `gen.File` with the
  named rule sets of the package and calls `File.Write`. So a consumer of
  that package builds with `go build` and runs no generator. The harness of
  this module does it for the case `markup`
  (`internal/bench/cmd/markupmatchers`; `TestMarkupMatchersUpToDate`).
- **The fingerprint** identifies a rule set: its rules, their order and their
  token types. The generator writes the fingerprint of its input into the
  code that it generates, beside the encoded tables of the automaton, and
  the generated code registers both with `matcher.Register` from an `init`
  function (`TestFileTables`, `TestFileHeader`). The generated code imports
  only `exp/matcher`, which imports `rules/core`, so the format of the
  tables and the fingerprint are registered before it runs. It imports
  `exp/matcher` under the name `bytescanmatcher`, so it compiles in a
  package that declares a name `matcher` of its own
  (`TestFileCompilesBesideMatcher`).
- **The generated file explains itself.** Its header says that it is
  generated, what its tables are and their format version, the command that
  writes it again, and each rule set with its fingerprint, its token types in
  order and its sizes (`TestFileHeader`).
- **A scanner finds its generated code by the fingerprint.** When a scanner
  builds its rules, the fingerprint of its rules is computed and looked up. A
  match selects the generated code. No match selects the VM. Consumer code
  does not name the generated code (`lookupMatcher`;
  `TestMarkupUsesMatcher` in `internal/bench`).
- **Stale code is never used.** When someone changes a rule and does not
  generate again, the fingerprint no longer matches, and the scanner uses the
  VM. The program is slower and still correct. The generated test then fails
  and names the command (`TestMarkupMatchersStale`).
- **The registry keeps the first matcher of a fingerprint**
  (`TestRegisterMatcherKeepsFirst`). Two matchers with one fingerprint were
  generated from the same rule set in the same format. Tables in the current
  format that do not decode, as in a file edited by hand, make
  `matcher.Register` panic (`TestMatcherMalformedTablesPanic`,
  `TestRegisterMatcherRefuses`).

What the fingerprint is computed from was
[question 34](design-principles.md#question-34). The owner decided it on
2026-12-07 and accepted the answer below
([decision log](design-principles.md#owner-decisions)). `rules/core` computes
it (`fingerprintOf`); the tests of `rules/core/fingerprint_test.go`, such as
`TestFingerprintChanges` and `TestFingerprintCallerClass`, check it. The
format of the hashed input is internal and not approved.

The fingerprint is a cryptographic hash of these parts, so that two
different rule sets do not share one by chance:

- **The structure of each rule.** Every rule that `rules/core` builds
  carries a graph of nodes. The fingerprint takes the kind of each node, its
  parts in order, and the bounds of a counted repetition. Two rules built the
  same way give the same part, even when they are two values
  (`TestFingerprintSameSetTwice`).
- **What each primitive does.** A primitive enters by its kind and its
  parameters: the runes of a literal, whether it ignores case, and the
  counts of a run of a class. A literal that ignores case also enters by the
  symbols that match each of its runes, so that the case rules of Go cannot
  change a token without changing the fingerprint
  (`TestFingerprintCaseFolding`).
- **Each class, by its answers.** A class enters by its answer for each of
  the 256 runes U+0000 to U+00FF (`TestFingerprintCallerClass`,
  `TestFingerprintUnicodeClassAboveLatin1`).
- **The order of the rules,** as they are registered.
- **The token type of each rule.**
- **The version of the format of the generated code.** The generator writes
  it. A change to the generator that changes the code for the same rule set
  raises it (`codeFormatVersion`; `TestFingerprintFormatVersion`). The
  version of the generator itself does not enter: two generators that write
  the same code give the same tokens.

Nothing else enters: not the names of Go variables, not where the rules are
written, and not the cursor or the per-token bound. The scanner checks the
cursor apart from the fingerprint (see
[When a scanner uses the VM](#when-a-scanner-uses-the-vm)), and the
per-token bound acts outside the automaton.

Why a class enters by its answers:

- A class is a Go function. Go cannot compare two functions, and a program
  cannot hash the code of a function. So a class cannot enter by its name or
  by its code.
- On a byte cursor, a class is asked only about the runes U+0000 to U+00FF.
  By [practice 6](../rule-authoring.md#practice-6-progress-and-purity), it
  gives the same answer each time. So its 256 answers describe it
  completely for a first version.
- This covers the classes of `rules/core` and a class that a caller supplies
  as a function in the same way. The [table compiler](table-compiler.md)
  relies on the same fact: it builds the rows of a table for those runes by
  asking the classes.
- A class that breaks practice 6 can give another answer later. Then the
  VM can give other tokens too, as the documentation of a class says. The
  fingerprint is no weaker than the VM there.

**Current contract:** the parts of one rule are computed once for all the
scanners that use it, because the graph of a rule does not change after it
is built (`partOf`; `TestFingerprintPartsReused`):

- The part of each node is kept in the node, at the first fingerprint of a
  set that holds it. A later fingerprint, of any scanner, combines the parts
  of its rules. A node that several rules share is also hashed once
  (`TestFingerprintSharedRuleValue`).
- The part lives as long as the rule. Nothing else holds it, so a program
  that builds many rules over time keeps the parts of the rules that it
  still holds, and no others (`TestFingerprintKeepsNoRule`).
- Scanners that build at the same time compute the same part, and one of
  them is kept (`TestFingerprintConcurrentBuilds`).
- The part is kept by `rules/core`, not by the VM, as
  [principle 1](design-principles.md#principle-1-stateless-stack-model)
  requires.

So a class is asked about its 256 runes once for each rule value, not once
for each scanner. A class that breaks practice 6 keeps the answers of the
first fingerprint, as a table of the table compiler keeps the rows that it
built.

The answer meets the two conditions of the question. Two sets with the
same fingerprint have the same structure, the same answers, the same order,
the same types and the same format, so the generator gives them the same
code and the same tokens. A change that can change a token changes one of
those parts, and so the fingerprint. A change that cannot, such as a rule
written another way with the same tokens, may still change the fingerprint
(`TestFingerprintRuleBuiltAnotherWay`). The scanner then uses the VM: it is
slower, never wrong.

The owner did not choose two other answers:

- **A caller's class is not covered in a first version.** A set with such a
  class uses the VM. This is narrower and safe. It needs `rules/core` to
  mark its own classes, because a function value does not say who wrote it.
- **The fingerprint is a hash of the combined automaton.** It is exact by
  construction. But each scanner would build the automaton when it is built,
  which is the work that the generator exists to do before the program runs.

## The matcher path

**Current contract.** A scanner on the matcher path steps the automaton once
for each symbol that it reads, where the VM calls each active rule
(`rulesProcessor.processMatcher`). Everything else is the scanner of today,
and the tests of `rules/core` compare each part with the VM:

- the cursor, with its buffer, its checkpoints and its stream
  (`TestMatcherPathRewind`);
- `ErrMoreInput`, and a token that is lexed again after it
  (`TestMatcherPathMoreInput`);
- the token, with its text, its span, its lines and its columns, and the
  lookahead record of `NextLookahead` (`TestMatcherPathMatchesVM`);
- the per-token bound (`TestMatcherPathTokenBound`);
- lexical modes and the mode driver (`TestMatcherPathMarkup`);
- the locks: scanners in several goroutines share one matcher
  (`TestMatcherConcurrentScanners`).

A scanner on it decides a token at the same symbol as the VM: when no rule
can read another symbol, or at the end of input (`TestProcessMatcher`,
`TestMatcherCounters`).

So the matcher path needs no new exported name for a consumer. The names that
it adds are for generated code and for tests, and they are all in the
experimental package `exp/matcher` (owner decision, 2026-12-08):
`matcher.Register`, `matcher.UseVM`, `matcher.InUse`, `matcher.Rule`,
`matcher.Set` and `Set.Encode`, and its subpackage `exp/matcher/gen` with
`File` and `File.Write`. The stable packages `bytescan` and `rules/core`
export none of them: `exp/matcher` reaches the scanner through the internal
package `internal/scanbridge` and `rules/core` through
`internal/corebridge`, which those packages fill from their `init`
functions. `matcher.Register` takes the tables as an opaque string with a
version of its format, and no matcher type is exported.

## The lean path

**Current contract** for a text in memory (`exp/lean`); **Intended
capability** for a stream. Names and signatures in `exp/lean` stay
changeable.

On 2026-12-30 the owner answered [question 36](design-principles.md#question-36)
by approving the shape below with four amendments: (1) byte mode is the only
fast mode; (2) a scanner can be set to a new text without an allocation;
(3) the per-token size limit is in the first version, keeping the
speculative lookahead budget semantics of
[resources and streams](resources-and-streams.md#speculative-lookahead-limits);
and (4) the first version is for a text in memory under `exp/` (`exp/lean`),
with calls that a stream version can share.

The lean path is for a consumer that scans forward and keeps its own view of
the text.

- **The token is a value:** the token type, the byte offset and the byte
  length. Nothing is allocated for a token. A consumer that needs the bytes
  of a token reads them from its own text, or from the scanner until its
  next call.
- **Modes.** The consumer names the rule set of the next token. A switch
  costs nothing.
- **A text in memory.** The scanner reads the text directly. The consumer
  can read and set the position, so a look ahead and a return to an earlier
  offset are assignments.
- **A stream.** The scanner reads through a buffer of its own. When the
  buffer ends inside a token, it keeps the token in progress, reads more, and
  continues the same token. When the source has no input now
  (`cursor.ErrMoreInput`), the scanner returns that signal and consumes
  nothing, and the next call lexes the token again from its start, as
  `Scanner.Next` does.
- **A look-back window on a stream** (owner decision, 2026-12-06). The
  consumer may set a window of N bytes. The scanner then keeps the last N
  bytes before the position when it refills, and the consumer may set the
  position back anywhere within them. The default window is zero: the stream
  is read forward only, and a scan that never goes back pays nothing for the
  window. A return past the window is an error, never a wrong token. A
  window is a bound: a consumer that goes back without one holds its text in
  memory, or uses the matcher path, which keeps the checkpoints of the
  cursor.
- **Lines and columns are a request,** not a part of every token. The
  scanner can record where each line starts while it reads, and answer for
  an offset when the consumer asks.
- **One user.** A lean scanner takes no lock. A consumer that shares one
  guards it.

What the lean path does not give in a first version:

- **A stream and its look-back window** (deferred to a later ticket).
- **A return on a stream past the look-back window.** There are no marks
  that a consumer sets and releases for each look ahead.
- **Text mode:** runes above U+00FF, rune offsets and rune columns.

**Owner decision on question 36 (2026-12-30).** The in-memory lean path is
built in `exp/lean` (`New`, `Reset`, `Next`, `Pos`, `SetPos`, `LineCol`,
`WithMaxTokenBytes`, `NewRuleSet`, `RuleSet.UsesMatcher`). Names and
signatures in `exp/` stay changeable.

- **One scanner for each input, reusable without allocation.** A consumer
  builds a lean scanner from a text in memory (`lean.New`) and may set it to
  a new text with `Reset` without allocating (`TestZeroAllocsGenerated`).
  A future stream constructor can return the same `Scanner` with the same
  calls.
- **The rule set is an argument of each call.** The consumer asks for the
  next token (`Next(rs)`) and passes the rule set of that token with the
  call. The scanner keeps no mode of its own. A switch of mode is the choice
  of another argument, so it costs nothing.
- **The consumer gets a lean rule set from its rules (`NewRuleSet`).** The
  lean rule set finds its generated matcher by the fingerprint, as a scanner
  finds its generated code. When there is no generated code, or when the
  build tag `bytescan_vm` or `matcher.UseVM(true)` forces the VM, the lean
  rule set decides each token with the VM (`TestVMFallbackParity`). The
  zero-allocation guarantee covers the generated backend (`TestZeroAllocsGenerated`),
  not the VM fallback.
- **The token** is a value (`lean.Token`): `Type`, `Off`, `Len`, and `After`
  (speculative lookahead bytes read past the token).
- **The per-token size limit (`WithMaxTokenBytes`).** The budget counts
  every byte examined while deciding a token, including speculative
  lookahead past the winning token. Over the budget, `Next` leaves the
  position unchanged and returns an error satisfying both
  `errors.Is(err, bytescan.ErrTokenTooLarge)` and
  `errors.Is(err, cursor.ErrRetentionExceeded)`
  (`TestMaxTokenBytesBothBackends`).
- **The position** is a byte offset from the start of the input (`Pos`,
  `SetPos`). On a text in memory, any offset in `[0, len(in)]` is valid. An
  offset outside that range returns `ErrInvalidOffset` and changes nothing
  (`TestPosSetPosAndReset`).
- **Lines and columns on request (`LineCol`).** `LineCol(off)` computes the
  1-based line and 0-based byte column in byte mode (only `0x0A` ends a
  line, matching `cursor.NewByteReader`). A consumer that never asks pays
  nothing (`TestLineCol`).

## Turning it off

**Current contract** (`TestUseVM` in `rules/core`):

- **The build tag `bytescan_vm`** forces the VM for the whole program
  (owner decision, 2026-12-06; `vmByDefault` in `vm_on.go` and `vm_off.go`).
- **A run-time switch,** `matcher.UseVM`, forces the VM without a new build,
  for a user who wants to rule the generated code out. It applies to the
  scanners that choose their path after the call; a scanner keeps the path
  that it chose.
- **Both paths are always compiled.** The tag selects a default. It removes
  neither the VM nor the generated code from the program, so that one test
  can run both and compare them: `matcher.UseVM(false)` turns the matcher
  path on in a build with the tag (`TestMarkupUsesMatcher` in
  `internal/bench`).

## The proof of equal tokens

The reference rule is checked, not assumed.

- **A differential test for each generated rule set.** **Current contract.**
  The generator writes a test beside the generated file. For each rule set
  it builds the fingerprint and the tables again from the rules of the
  package and compares them with the file byte for byte, checks that a
  scanner of the rules on a byte cursor uses the matcher, and lexes inputs
  that reach every state and every byte class with the VM and with the
  matcher, comparing every token (`TestBytescanMatchers` in
  `internal/bench`, written by `gen.File.Write`; `TestFileWrite`).
- **A differential fuzz test,** where the package has a fuzz target: any
  bytes, both paths, the same tokens. **Intended capability:** the generator
  does not write one.
- **The generator's own tests** compare both paths on the rule sets of the
  reference cases that it covers and on rule sets built to reach its limits:
  ties, the end of input inside a token, the unknown token, counted
  repetitions, a rule set over the budget. **Current contract**
  (`TestAutomatonMatchesVM`, `TestAutomatonLongTokens`,
  `FuzzAutomatonMatchesVM`, `TestMatcherPathMatchesVM`,
  `TestAutomatonRefusals`).
- **On a stream,** the lean path is compared with the VM for buffers of many
  sizes and for sources that return their input in small pieces and with
  `ErrMoreInput` between them. **Intended capability,** with the lean path.

## The counters

**Current contract** for the matcher path (`TestMatcherCounters` in
`rules/core`, under the tag `bench`). Two engine counters count it:
`MatcherSteps`, one for each symbol that a matcher reads, the synthetic
end-of-input symbol excluded, and `MatcherTokens`, the tokens that a matcher
decided. The existing counters keep their meaning: on the matcher path the
counts of rule calls, of pushbacks and of live rules are zero, because no
rule is called. The [measurement contract](measurement.md#the-generated-path)
describes them. The counters of the lean path are an **Intended
capability**.

## The design principles

- **Principle 1 stays as it is.** It describes the VM, and the VM does not
  change: it still keeps no state on a rule's behalf, and it still calls
  every rule for every symbol. The generated code is not the VM. It is a
  second execution of the same rule set, held to the reference rule.
- **The decision of 2026-11-23 stands.** No form of the
  [table compiler](table-compiler.md) bypasses the VM, and form B is not
  built. The production mode is not a form of the table compiler inside the
  VM: it is generated code beside it.
- **Principle 3, rules are free, limits the first version.** A rule that
  `rules/core` did not build can do anything, so the generator cannot read
  it. A rule set with such a rule uses the VM. Whether such rules can be
  covered later, by calling them and following the rules that they return,
  is [question 35](open-questions.md#question-35).
- **Principles 2, 4 and 5** hold on the generated paths as on the VM: a pure
  core rule returns no bad verdict, a scanner reports only the type, the text
  and the span (or their lean form), and a pure core rule has no lookahead.

## What a first version leaves out

**Current contract** for the matcher path. Each of these uses the VM, with
the same tokens:

- a rule set with a rule that `rules/core` did not build
  (`TestFingerprintHandWrittenRule`, `TestMatcherSetEncodeRefusals`);
- lookahead rules (`TestFingerprintLookahead`, `TestAutomatonRefusals`);
- a rule set whose automaton is over the budget (`TestAutomatonRefusals`).

UTF-8 lowering of Unicode character sets (`matcher.Set{UTF8: true}`) is
supported for text cursors (`cursor.NewReader`), with distinct UTF-8
fingerprints over all valid Unicode scalars and scalar-width miss handling
(`TestUTF8MatcherEqualTokensAllPaths`, `TestUTF8MatcherMalformedInput`,
`TestUTF8MatcherPerTokenLimitMultibyteScalar`,
`TestUTF8MatcherClassAboveLatin1Disambiguation`). Raw-byte mode
(`matcher.Set{UTF8: false}`, `cursor.NewByteReader`) remains unchanged.

## Open questions

The questions of this page, in [open questions](open-questions.md):

- [35](open-questions.md#question-35): rules that `rules/core` did not build.

Four questions of an earlier draft are closed:
[32](design-principles.md#question-32), a return to an earlier offset on a
stream, and [33](design-principles.md#question-33), the name of the build
tag, both on 2026-12-06; [34](design-principles.md#question-34), what the
fingerprint of a rule set is computed from, on 2026-12-07; and
[36](design-principles.md#question-36), the shape of the lean API, on
2026-12-30.
