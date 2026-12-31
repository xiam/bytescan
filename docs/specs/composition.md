# Composition (`rules/`)

Part of the [core contract](core-contract.md). Statuses follow the
[status convention](core-contract.md#status-convention).

This document records the capabilities that let a consumer **describe** a scanner
from reusable parts rather than hand-rolling automata, and the composition
contract of the combinators in `rules/core`. The engine keeps the same
execution contract throughout (maximal munch, registration-order ties,
committed spans, progress guarantee; see the
[rule and VM contract](rule-vm-contract.md)). The tier model and the import
rules are in [docs/rules.md](../rules.md). Capabilities that live above
`Next()`, such as lexical modes and post-match actions, are in
[Layers above `Next()`](layers.md).

## Contents

- [Construction capabilities](#construction-capabilities)
- [Composition and ambiguity](#composition-and-ambiguity)

## Construction capabilities

Each capability carries its own status. A **Current contract** capability has
shipped in the `rules/` packages and cites the tests that pin it; the exact API
is the Go documentation of each package. An **Intended capability** records
only the semantics: it approves **no** method signature, **no** data structure
and **no** implementation roadmap, and nothing in it is available API.

- **Reusable literals and character classes. Current contract.** `rules/core`
  matches an exact literal (`Literal`), a literal under Unicode simple case
  folding (`LiteralIgnoreCase`), one of several literals (`AnyLiteral`), a
  literal that no rune of a class follows (`Keyword`), one rune of a class
  (`Rune`) and a run of runes of a class (`RuneRun`). It also matches one of
  several literals under simple case folding (`AnyLiteralIgnoreCase`) and the
  longest of several words, with or without case folding, that no rune of a
  guard class follows (`Keywords`, `KeywordsIgnoreCase` and their `WithGuard`
  forms; evidence: `TestKeywords` and `TestKeywordsMatchKeywordChoice` in
  `rules/core/keywords_test.go`). A class is the type
  `core.Class`, with ASCII classes, a set (`RuneSet`), a range (`RuneRange`)
  and the operations `Not`, `Or` and `And`. Evidence:
  `TestCoreMatchesRegexpOracle` and `TestCoreClassesMatchRegexpOracle`
  (`tests/core_oracle_test.go`, the regexp oracle), `TestKeyword`
  (`rules/core/lookahead_test.go`), and `TestConstructorPanics`
  (`rules/core/construct_test.go`, invalid arguments panic at construction).
- **Unicode categories. Current contract.** The classes `UnicodeLetter`,
  `UnicodeMark`, `UnicodeNumber`, `UnicodePunct`, `UnicodeSymbol` and
  `UnicodeSeparator` are the Unicode general categories, and `UnicodeTables`
  and `UnicodeScript` build a class from Unicode tables and scripts, so a rule
  can say "any letter" without an ASCII-only hand-written test. Evidence:
  `TestCoreClassesMatchRegexpOracle` (`\pL`, `\pM`, `\pN`, `\pP`, `\pS`,
  `\pZ`, `\p{Greek}`, `\p{Han}` and `\p{Lu}` rows).
- **Sequence, alternatives, repetition and optional. Current contract.**
  `Sequence`, `Choice`, `ZeroOrMore`, `OneOrMore`, `Repeat` and `Optional`
  express "A then B", "A or B", "zero or more A", "one or more A", "between
  min and max A" and "optional A", with the semantics under
  [Composition and ambiguity](#composition-and-ambiguity). Evidence:
  `TestCoreCombinatorsMatchRegexpOracle`
  (`tests/core_combinator_oracle_test.go`),
  `TestRepeatOfRuneMatchesClassRepeatOracle` and
  `TestRuneRunMatchesOneOrMoreRune` (`tests/core_oracle_test.go`), and
  `TestRepeatAcceptsBoundaryCounts` (`rules/core/construct_test.go`).
- **Reuse of a rule value. Current contract.** One rule value, built once, can
  be registered on several scanners and composed into several rules, because a
  rule keeps its state in the `Rule` values it returns. Evidence:
  `TestRuleReuse` (`rules/core/construct_test.go`) and `TestCombinatorReuse`
  (`rules/core/combinator_test.go`).
- **A lookahead helper for hand-written rules. Current contract.**
  `core.PushBack(n, state)` builds the one pushback chain with which a
  hand-written rule settles on a match shorter than what it has read, as
  practice 5 of the [rule-authoring standard](../rule-authoring.md) requires.
  Evidence: `TestPushBack` (`rules/core/lookahead_test.go`).
- **Named rules. Intended capability.** A rule that can be referenced by name,
  so that a rule can refer to another rule, or to itself, before that rule is
  built. A Go variable that holds a rule value is reuse, not this capability:
  a combinator takes built rules only. Until it exists, a recursive construct
  such as nested parentheses needs a hand-written rule.
- **Common tokens and specified formats. Current contract.** `rules/base`
  provides programming-language tokens (whitespace, line breaks, identifiers,
  integers, decimals and floats, quoted and raw strings, line and block
  comments) and human-text tokens (`Word`, `TextNumber`, `Punctuation`,
  `PunctuationRun`, `Symbol`, `ScriptRun`). `rules/special` provides `URL`
  (an RFC 3986 subset), `Email` (the WHATWG HTML valid email address) and
  `Emoji` (the UTS #51 sequence grammar). Each constructor comment documents
  its expression or grammar and its deviations from any specification; `Word`
  approximates UAX #29, and `Emoji` checks the shape of a sequence, not its
  RGI membership. Evidence: `TestBaseCodeRulesMatchRegexpOracle`
  (`tests/base_code_oracle_test.go`), `TestBaseTextMatchesRegexpOracle`
  (`tests/base_text_oracle_test.go`), `TestSpecialMatchesRegexpOracle`
  (`tests/special_oracle_test.go`), `TestCodeScanner`
  (`rules/base/code_test.go`), `TestTextMultilingualStreams`
  (`rules/base/text_test.go`), `TestEmojiRGISequences` and
  `TestSpecialWithBaseRules` (`rules/special/special_test.go`).
- **Byte values. Current contract.** `rules/octet` matches the bytes of an
  input read through `bytesource`: one byte (`Any`, `Set`, `Range`), a byte
  sequence (`Literal`), exactly `n` bytes (`Fixed`), a signature followed by
  exactly `n` bytes (`Record`), and an unsigned LEB128-style integer field
  (`Uvarint`). Every rule is a composition of `rules/core`, so it registers
  and composes like any other rule; `n` is at most `octet.MaxFixed`. A field
  whose length is stored in the data is read by a driver, not by a rule; see
  [Byte reads](layers.md#byte-reads-bytesource). Evidence:
  `TestOctetMatchesRegexpOracle` and `TestOctetClassesMatchRegexpOracle`
  (`tests/octet_oracle_test.go`), `TestRulesCompose`,
  `TestFixedBuildCostIsBounded` and `TestConstructorPanics`
  (`rules/octet/octet_test.go`).

## Composition and ambiguity

**Current contract** for the combinators of `rules/core` (`Sequence`, `Choice`,
`Optional`, `ZeroOrMore`, `OneOrMore`, `Repeat`, `FollowedBy`,
`NotFollowedBy`). This was open design question 8, closed by the owner decision
of 2026-11-13 ([decision log](design-principles.md#owner-decisions)).

### Match endpoints

An endpoint is the position just past the symbols matched by a rule. A
registered rule starts at the current token start. Its parts can start at
later positions.

- *Choice* makes every endpoint of its alternatives available to an enclosing
  combinator. The order of alternatives has no effect on those endpoints.
- *Sequence* starts each part at every endpoint of the preceding part. Only
  endpoints reached after the last part count as complete sequence matches.
  At the top level, the composed rule's match is the longest complete one.
  Evidence: `TestSequenceChoiceEndpoints`
  (`rules/core/combinator_test.go`), `TestCoreCombinatorsMatchRegexpOracle`
  (`tests/core_combinator_oracle_test.go`), and `TestEngineMatchesReference`
  (`rules/core/engine_internal_test.go`).
- *Empty matches and repetition.* An empty match ends where it starts.
  `Optional` supplies this endpoint so that the next part of a sequence can
  start at the same position. Repetition starts the next iteration from an
  endpoint of the preceding one and contributes endpoints at the allowed
  counts. Required copies of a nullable part may match empty. The unbounded
  loop starts an iteration at a position only once, including when a
  lookahead inside the repeated part decides late. Evidence:
  `TestNullableRepetitionWithLookahead` and the `(?:a?){2,3}b` case of
  `TestCoreCombinatorsMatchRegexpOracle`.
- *Opaque parts.* A rule exposed to the combinators as an opaque part, such as
  a hand-written rule or a wrapper around a core rule, follows the VM's rule
  protocol, including pushback. The enclosing rule can use only the
  endpoints that this part reports through accepts that grow its match.
  Evidence: `TestSequenceWithPushBackChain`, `TestOpaqueRuleIsAtomic`, and
  `TestWrappedCoreRuleIsOpaque`.

The following byte offsets count from the token start for
`Sequence(Choice(Literal("a"), Literal("ab")), Literal("b"))`.

| Input | Choice matches `a` | Choice matches `ab` | Complete endpoints |
| --- | --- | --- | --- |
| `ab` | The suffix starts at 1 and ends at 2. | The suffix starts at 2, at EOF, and fails. | 2 |
| `abb` | The suffix starts at 1 and ends at 2. | The suffix starts at 2 and ends at 3. | 2, 3 |

### Token commitment

- *Longest match and ties.* Each composed rule competes as one registered
  rule. The scanner commits the longest accepted match. On `abb` the example
  rule matches through offset 3 and beats a separately registered
  `Literal("ab")`. On `ab` both rules match through offset 2, so whichever was
  registered first supplies the token type. Evidence:
  `TestSequenceChoiceEndpoints`, `TestCombinatorTies`, and
  `TestEqualMatchesResolveToTheFirstRegisteredRule`
  (`tests/scanner_matching_test.go`).
- *Progress.* Only positive-width matches become tokens. On input `b`,
  `Optional(Literal("a"))` can contribute offset 0 in a composition, where
  a suffix could still consume the `b`. With only that optional rule
  registered, the scanner emits one `UNKNOWN` token for the `b`. With no real
  input left, `Next` returns `io.EOF`. Evidence: `TestNullableRuleAlone`, the
  `a?b` case of `TestCoreCombinatorsMatchRegexpOracle`, and
  [Progress and zero-length behavior](rule-vm-contract.md#progress-and-zero-length-behavior).
- *EOF.* True EOF ends the competition. A required suffix that still needs
  input cannot complete, and earlier complete matches remain eligible.
  A custom rule can settle at EOF with a pushback that excludes the synthetic
  EOF symbol. The VM discards an accept that includes that symbol. Evidence:
  `TestScannerEdgeCasesAtEOF`, `TestAcceptOfEOFSymbolIsDiscarded`
  (`tests/scanner_eof_test.go`), and
  [EOF handling](rule-vm-contract.md#eof-handling).

### Other composition behavior

- *Settling.* A composed rule settles with delayed acceptance: it accepts
  when everything read matches, and otherwise ends with one terminal
  pushback chain to its longest match, as in
  [Lookahead combined with a longer match](rule-vm-contract.md#lookahead-combined-with-a-longer-match).
  It never returns an unsupported
  [chain ending](rule-vm-contract.md#chain-endings). Evidence:
  `TestLookaheadDelayedAcceptance` (`rules/core/combinator_test.go`), whose
  composed `abcd(?=ef)|abcdefgh` gives the streams of the hand-written rule.
- *Lookahead.* `FollowedBy(r, ahead)` is `r(?=ahead)` and
  `NotFollowedBy(r, ahead)` is `r(?!ahead)`; the end of input stops every
  pending lookahead without a match. Evidence: `TestFollowedBy`,
  `TestNotFollowedBy`. A negative lookahead decides only after every
  negative lookahead inside it has decided. Evidence: `TestNestedLookahead`.
- *State.* A composed rule keeps its per-token state in the `Rule` values
  it returns ([principle 1](design-principles.md#principle-1-stateless-stack-model));
  one rule can serve several scanners at once, and a `Rule` value from the
  middle of a token may be called again, also concurrently. The option of a
  VM that holds a composed rule's state is closed (question 9 in the
  [decision log](design-principles.md#question-9)). Evidence:
  `TestCombinatorReuse`.
- *Classes.* A class that a rule of `rules/core` or `rules/base` takes, a
  `core.Class` and any predicate that the caller converts to one, gives the
  same answer for the same rune and has no side effect. The same holds for a
  class that `Not`, `Or` or `And` builds. This is a requirement on the
  caller, adopted by the owner on 2026-11-23 in the words "Adopt practice 6
  (Recommended)" ([practice 6](../rule-authoring.md#practice-6-progress-and-purity)).
  Nothing checks it at run time. The tokens of a rule whose class breaks it
  are not specified: `rules/core` may ask a class about a rune once and reuse
  the answer, as the form A table of the
  [table compiler](table-compiler.md) does. **Current contract, no test
  yet:** on the engine, a class leaf asks its class at each symbol
  (`classMatcher.step`, `rules/core/node.go`). A table asks it about each rune
  from U+0000 to U+00FF when it builds its rows (`tableBuilder.row`), and
  about a rune above U+00FF when it steps that rune for its cache
  (`tableState.farStep`, `rules/core/table.go`).
- *Cost.* A composed rule runs on one of two paths, and its cost depends on
  the path.
  - *The table.* A pure core rule, whose parts are all primitives of
    `rules/core` with no lookahead and no opaque part, runs on a table. The
    table is built at the first symbol that the rule reads
    (`tableRule.first`), and the VM shows that first symbol to every
    registered rule (`TestTableRulesTabled`). After the build, a step on a
    rune from U+0000 to U+00FF is one lookup and calls no leaf
    (`tableState.step`). A step on a rune above U+00FF is one lookup in a
    cache of bounded size, or one step of the engine, which the cache keeps
    while it has room (`tableState.far`, `TestTableCacheBounded`). A step to
    a set of threads that the table does not have continues on the engine
    for the rest of the token (`tableState.farStep`). The table gives the
    tokens of the engine (`TestTableMatchesEngine`).
  - *The engine.* A composed rule with an opaque part or a lookahead runs
    on the engine (`TestTableRulesTabled`). So does a pure core rule whose table is
    over the state bound or the work bound (`maxTableStates`,
    `maxTableWork`); it keeps the engine for good, with the same tokens
    (`TestTableBudgetFits`, `TestTableBudgetBoundsCounts`). Each
    combinator's doc comment states its leaf calls per input symbol on the
    engine, pinned by `TestCombinatorCost`, which runs each rule on the
    engine. On the engine, runs of core parts in the same state are merged.
    Runs of opaque parts are not merged, and neither are the runs of a
    lookahead from different ends of its rule. So overlapping repetition of
    a hand-written rule, and a lookahead that overlaps a repetition, cost
    time quadratic in the token length. Evidence:
    `TestOpaqueZeroOrMoreIsNotMerged`, `TestLookaheadIsNotMerged`.
  - *The first use.* The build of a table is paid once for each rule value,
    at its first symbol. A rule over a bound pays for the build up to the
    bound before it keeps the engine. For a program that lexes one short
    input with new rule values, the builds can cost more than the engine
    would cost on the whole input. The cold cases `coldjson` and
    `coldbudget` of the benchmark harness measure that first use
    (`coldCases`, `internal/bench/cold.go`).
