# VM design principles and decision log

Part of the [core contract](core-contract.md). Statuses follow the
[status convention](core-contract.md#status-convention).

This document holds the five VM design principles, the evidence that the
engine conforms to each of them, and the decision log: owner decisions, closed
design questions, and the history of the known deviations.

## Contents

- [VM design principles](#vm-design-principles)
  - [Principle 1: stateless stack model](#principle-1-stateless-stack-model)
  - [Principle 2: the VM checks boundaries](#principle-2-the-vm-checks-boundaries)
  - [Principle 3: rules are free](#principle-3-rules-are-free)
  - [Principle 4: the VM only reports matches](#principle-4-the-vm-only-reports-matches)
  - [Principle 5: lookahead belongs to the rule](#principle-5-lookahead-belongs-to-the-rule)
- [Decision log](#decision-log)
  - [Owner decisions](#owner-decisions)
  - [Closed design questions](#closed-design-questions)
  - [Known deviations](#known-deviations)

## VM design principles

**Status: Design principle (non-negotiable).** The owner stated these five
principles on 2026-11-12. The stateless design is deliberate, not accidental.
Every change to the engine must keep all five. A change that would break one is
rejected; changing a principle is an owner decision, not part of an engine
change.

Each principle is followed by its current conformance at `master`, as Current
contract statements. The engine conforms to all five. Where a behaviour is
specified in another document, the conformance entry links to it and does not
repeat it. The [known deviations](#known-deviations) that the engine had
against these principles are history.

Code is cited by symbol. `processSymbol` is `rulesProcessor.processSymbol` in
`processor.go`, and `nextToken` is `Scanner.nextToken` in `bytescan.go`.

### Principle 1: stateless stack model

**Design principle (non-negotiable).** The VM is based on a simple stack of the
symbols read for the token in progress. The VM keeps no state on a rule's
behalf. For one token it holds only:

- the stack: the symbols read for this token;
- the read position;
- the boundaries;
- per-rule bookkeeping: each rule's current `Rule`, its longest accepted
  length, and whether it is still active.

The VM resets all of it before the next token starts, so nothing carries over
from one token to the next. The VM never holds marks, modes, or any other state
on a rule's behalf, and it keeps no count for a rule across symbol steps. A
rule's own state is the `Rule` value it returns.

**Current contract — conformance.** The engine conforms.

- **The per-token holdings.** The stack is `rulesProcessor.buf`;
  `processSymbol` pushes every symbol it is given on it, the synthetic EOF
  symbol included. The stack keeps each symbol as a packed entry, or in
  `rulesProcessor.wide` when the symbol does not fit in one, and
  `rulesProcessor.at` returns every symbol unchanged
  (`TestStackKeepsEverySymbol`). It is the only copy of the token's symbols:
  `nextToken` keeps none of its own and copies the winning text from the stack
  (`rulesProcessor.CopyText`) before the next `Reset`. Over a `*cursor.Reader`
  the scanner also keeps, between two tokens, the symbols that the rules were
  shown past the end of the committed token (`Scanner.carry`, copied from the
  stack by `Scanner.keepCarry`) and the runes of its lean window that the rules
  were not shown (`Scanner.leanWin`). This is input that the scanner decoded
  and did not consume, not rule state: the next token shows it to the rules
  again from its first symbol, and the processor state is reset as before
  (`TestCarryIsUsed`, `TestLeanReadPathMatchesPublic`). The slice
  `Scanner.carry` keeps its capacity across tokens. The per-rule bookkeeping
  is `ruleState.rule`, `ruleState.lastAccept`, and `ruleState.isActive`. The
  read position is the cursor together with the in-flight checkpoint that marks
  the token start (armed by `remarkSlot` at the start of `nextToken`). The
  boundaries are the length of the stack, the number of real symbols read
  (`read` in `nextToken`: the stack without the EOF symbol, which is always
  its last), and the per-token byte count `tokenBytes`, a local of one
  `nextToken` call.
- **Reset timing.** `rulesProcessor.Reset` runs from `Scanner.getProcessor`
  when the next token starts. Between two tokens the processor still holds the
  last token's symbols and `Rule` values, but nothing reads them before the
  reset. So the accurate statement is "reset before the next token starts;
  nothing carries over", not "cleared when the token ends". `Reset` returns
  every rule to the `Rule` it was registered with. Evidence:
  `TestScannerTokenSpans` (a multi-token stream in which every byte is covered
  by exactly one token, in order; it would fail if one token's rule state
  carried into the next).
- **The per-step pushback count.** Inside one `processSymbol` call the VM
  counts the pushbacks of one rule's chain. `pushbackCount` is declared inside
  the per-rule loop of `processSymbol`, so there is one count per rule per
  call, not one per call. The VM uses it to choose the popped symbol, to bound
  the chain, and to compute the match length. The count ends with that rule's
  turn. So the VM does count within one symbol step, and it keeps no count
  across symbol steps.
- **The stack is a model.** A pushback does not remove anything from
  `rp.buf`. The pushback loop of `processSymbol` reads
  `rp.at(len(rp.buf) - pushbackCount)`. So one rule's pushback cannot change
  what any other rule is shown, and the stack is the same for every rule
  within a step. Evidence: `TestPushBackIsPerRule` for the isolation between
  two rules.
- **Fields that persist across tokens.** These fields outlive a token. None of
  them holds state on a rule's behalf, and no rule can read any of them, so they
  do not break the principle:
  - `ruleState.initialRule` and `rulesProcessor.rules`: registration data, the
    `Rule` each type was registered with and the registration order.
  - `rulesProcessor.states`: the map that holds each rule's `ruleState`. The
    map itself persists; the bookkeeping in each entry is reset as described
    above.
  - `Scanner.rules` and `Scanner.rulesMap`: the registration table.
  - `Scanner.processor`: a cache of the processor, dropped by `AddRule` and
    rebuilt by `getProcessor`; its per-token contents are reset as described
    above.
  - `Scanner.cursor`: the stream position, owned by `bytescan/cursor`.
  - `Scanner.marks` and `Scanner.marksNext`: the context-window ring of
    checkpoints for committed tokens. They mark source positions for
    `Context`, not rule state. The context window is not a deviation.
  - `Scanner.canRemark` (a cursor capability) and `Scanner.maxTokenBytes`
    (a configured boundary).
  - `Scanner.mu` and `Scanner.rulesMu`: the locks.
- **State a rule keeps itself.** A rule is an ordinary Go function, and it may
  keep its own state in the closures of the `Rule` values it returns. That
  state is the rule's, not the VM's: the VM neither holds it nor resets it, and
  [returned-error rollback](rule-vm-contract.md#returned-error-rollback) does
  not undo it.

### Principle 2: the VM checks boundaries

**Design principle (non-negotiable).** Boundary checks are the VM's
responsibility, not the rule's. The VM validates every verdict a rule returns
against what it holds, including:

- a pushback past the bottom of the stack;
- a nil `next` where the verdict needs one;
- a match longer than the symbols read;
- a zero-length match;
- a `State` value outside the four defined constants.

`WithMaxTokenBytes` is unbounded by default (see `WithMaxTokenBytes`), so a
rule that never settles makes the VM retain input until the end of input.

**Current contract — conformance.** The engine conforms. The VM detects every
case in the list. Each reaction to a bad verdict retires only the rule that
returned it, or refuses only the bad match, so principle 3 holds for these cases
as well. The per-token byte bound below is a configured limit, not a verdict,
and fails only the token that exceeds it. Each reaction is specified once in
the rule and VM contract; this list names it and links there.

- **Pushback past the bottom of the stack, and a nil `next` with
  `StatePushBack`.** The rule is retired as a reject: the bounds rule of
  [Rule states and pushback](rule-vm-contract.md#rule-states-and-pushback).
- **Nil `next` with `StateContinue`.** The rule is retired; see
  [Rule states and pushback](rule-vm-contract.md#rule-states-and-pushback). A
  nil `next` with `StateAccept` is not a boundary violation: it records the
  acceptance and stops the rule.
- **A match longer than the symbols read.** Only an accept of the synthetic
  EOF symbol itself can be longer than the symbols read. The VM discards that
  verdict and retires the rule; see
  [EOF handling](rule-vm-contract.md#eof-handling). `nextToken` keeps a
  defensive length check that this makes unreachable.
- **A zero-length match.** The VM commits no empty token; see
  [Progress and zero-length behavior](rule-vm-contract.md#progress-and-zero-length-behavior).
- **A `State` outside the four constants.** The VM retires the rule as
  `StateReject` does and does not panic; see
  [Rule states and pushback](rule-vm-contract.md#rule-states-and-pushback).
- **A rule still active at the end of input.** After the EOF symbol the VM
  retires every rule that is still active, and `Process` always decides; see
  [EOF handling](rule-vm-contract.md#eof-handling). `nextToken` keeps a
  defensive check for an undecided processor after the EOF symbol that this
  makes unreachable.
- **The per-token byte bound.** When `WithMaxTokenBytes` is set, a token that
  would exceed it fails; see
  [Speculative lookahead limits](resources-and-streams.md#speculative-lookahead-limits).

### Principle 3: rules are free

**Design principle (non-negotiable).** A rule may do anything, including return
bad values. The VM reacts only to what it can do within its boundaries. A bad
value from one rule must not corrupt the VM, the stack, or another rule.

**Current contract — conformance.** The engine conforms. Every reaction listed
under principle 2 retires only the rule that returned the bad verdict: an
accept that the rule recorded earlier stays, and the other rules continue on
the same stack, so a sibling rule's valid match is emitted.

- A bad pushback or a nil `next`: evidence `TestScannerPathologicalRules` "Rule
  Returns nil with StatePushBack" (the bad rule is retired, and a sibling rule
  still wins `"a"`). A rule that never advances is contained by the pushback
  bound and the zero-length check under principle 2.
- An invalid `State`, an accept of the synthetic EOF symbol, and a rule still
  active at the end of input: evidence `TestInvalidStateRetiresRule`,
  `TestAcceptOfEOFSymbolIsDiscarded`, and `TestStillActiveAtEOFRetiresRule`.
- A rule that panics, on a direct call or as the next rule of a pushback
  chain, is retired for the current token as `StateReject` does, and lexing
  continues; the panic does not reach the caller. The behaviour is specified
  under [Panics](rule-vm-contract.md#panics).

### Principle 4: the VM only reports matches

**Design principle (non-negotiable).** The VM emits which rule matched and what
it matched: the type, the text, and the span. It performs no action and
interprets nothing. A consumer acts on that information.

**Current contract — conformance.** The engine conforms.

- `Next()` returns a token built from the winning type, the matched runes, and
  the committed span (the end of `nextToken`). The engine runs no hook and
  decodes nothing; see
  [Matched content](consumer-contract.md#matched-content-versus-transformed-or-decoded-values).
- **A rule's panic is not reported.** The VM retires the rule and discards the
  panic value; `Next()` returns the token chosen from the recorded accepts and
  no error. See [Panics](rule-vm-contract.md#panics).
- **`UNKNOWN` when no rule matches** (`rulesProcessor.Process`). Verdict:
  conforms. `UNKNOWN` is the VM's report that no rule matched one symbol; it is
  not an action and not an interpretation of the input. Evidence:
  `TestScannerProcessor` "No Matching Rules (produces UNKNOWN)".
- **`UNKNOWN` in place of the winning rule's type on a zero-length match**
  (the zero-length branch of `nextToken`). Verdict: conforms. This is the
  principle-2 boundary reaction: the VM refuses the zero-length match, so no
  rule matched a non-empty text, and the report says so. Evidence:
  `TestProcessZeroLengthMatch`.

### Principle 5: lookahead belongs to the rule

**Design principle (non-negotiable).** A rule decides how far to read and how
much to give back with `StatePushBack`. The VM applies the stack operation and
the boundary check.

**Current contract — conformance.** The engine conforms.

- The VM reads the next symbol while any rule is still active
  (`rulesProcessor.Process` reports "undecided" while a rule is active), so the
  rules decide how far a token reads. The VM has no lookahead mechanism of its
  own.
- Each `StatePushBack` pops one more symbol from the model stack and shows it to
  the returned `next`: the current symbol first, then earlier symbols in reverse
  order (the pushback loop of `processSymbol`). The boundary check is
  principle 2's. Evidence: `TestPushBackSymbolOrder`; `TestScannerProcessor`
  "Context-Aware Rules (BOL)" (the comment rule pushes back its terminator, so
  the terminator is not part of the comment).
- A pushback chain that ends in `StateContinue` or in a non-nil `next` with
  `StateAccept` is not remembered after the step; that ending is unsupported.
  See the chain endings under
  [Rule states and pushback](rule-vm-contract.md#rule-states-and-pushback).

## Decision log

Decisions and closed questions, newest first within each list. Each entry says
where the resulting contract now lives. A closed question keeps its number from
the [open questions](open-questions.md), so an old reference to it stays
meaningful.

### Owner decisions

- **2026-12-30 — the shape of the lean API (question 36).** The owner
  approved the proposed shape of the
  [lean path](production-mode.md#the-lean-path) with four amendments:
  (1) byte mode is the only fast mode; (2) a scanner can be set to a new
  text without an allocation; (3) the per-token size limit is in the first
  version, keeping the speculative lookahead budget semantics of
  `bytescan.Scanner`; and (4) the first version is for a text in memory, in
  an experimental package under `exp/` (`exp/lean`), with calls that a
  stream version can share. Names and signatures in `exp/` stay changeable.
  **Current contract** for the in-memory lean path (`exp/lean`,
  `TestZeroAllocsGenerated`, `TestMaxTokenBytesBothBackends`,
  `TestVMFallbackParity`, `TestLeanEqualTokensByteMode`); the stream version
  remains an **Intended capability**.
- **2026-12-08 — the generated path moves under `exp`.** Every exported name
  of the generated path moves into the experimental package `exp/matcher`,
  so the stable packages `bytescan` and `rules/core` export nothing
  experimental, and a change to the generator or its removal breaks no user
  of the stable API. The names are `matcher.Register`, `matcher.UseVM`,
  `matcher.InUse`, which takes the scanner, `matcher.Rule`, `matcher.Set`
  and `Set.Encode`, and the subpackage `exp/matcher/gen` with `File` and
  `File.Write`. They replace `RegisterMatcher`, `UseVM`,
  `Scanner.UsesMatcher`, `core.MatcherRule`, `core.MatcherSet`,
  `MatcherSet.Encode` and package `rules/core/matchergen`, which no release
  had. The registry, the choice of the path and the switch stay in
  `bytescan`, and the automaton builder, its encoder and the fingerprint stay
  in `rules/core`; `exp/matcher` reaches them through internal packages.
  **Current contract** (`TestStableImports` in `exp/matcher`;
  [production mode](production-mode.md#the-matcher-path)).
- **2026-12-08 — the generated path is optional and experimental.** The
  [production mode](production-mode.md) and every exported name of its
  generated path (`RegisterMatcher`, `UseVM`, `Scanner.UsesMatcher`,
  `core.MatcherSet`, `core.MatcherRule`, `MatcherSet.Encode` and package
  `rules/core/matchergen`) are experimental: they may change or be removed
  in any release, and the compatibility promise of bytescan does not cover
  them. Using them is optional, because the rules and the VM are the
  reference. **Current contract:** the comment of package `exp/matcher`,
  where the names moved later that day (see the entry above), the
  [guide](../guides/generated-code.md), the header of the generated file
  and the status of the production mode say so.
- **2026-12-08 — the cost of building a scanner without generated code.**
  A scanner on a byte cursor computed the fingerprint of its whole rule set
  each time it was built, even in a program with no generated code, as an
  internal measurement showed. The owner decided to remove that cost in the
  milestone of the matcher path, in two parts: a scanner computes no
  fingerprint while no matcher is registered, and the parts of a rule are
  computed once for all the scanners that use it. **Current contract**
  (`TestChooseMatcherEmptyRegistry`, `TestFingerprintPartsReused`;
  [production mode](production-mode.md#when-a-scanner-uses-the-vm)).
- **2026-12-08 — the names of the generator.** The owner accepted the
  exported names that the generator of the
  [production mode](production-mode.md#generated-code-and-the-fingerprint)
  proposed: `core.MatcherRule`, `core.MatcherSet`, `MatcherSet.Encode`, and
  package `rules/core/matchergen` with `File` and `File.Write`. They moved
  to `exp/matcher` later that day (see the first entry of the day).
  **Current contract** (`TestMatcherSetEncode`, `TestFileWrite`).
- **2026-12-07 — the names of the matcher path.** The owner decided the
  exported API of the [matcher path](production-mode.md#the-matcher-path):
  `RegisterMatcher(fingerprint string, tables string)`, whose tables are an
  opaque string with a version of its format, and no exported matcher type;
  `UseVM(on bool) (was bool)`, whose default the build tag `bytescan_vm`
  sets; and `(*Scanner).UsesMatcher() bool`. They moved to `exp/matcher` on
  2026-12-08 (see that entry). The owner also decided that the
  committed tables can be checked: the generated file explains itself in a
  header, and a generated test builds the tables again and compares them
  byte for byte. **Current contract** (`TestUseVM`, `TestFileHeader`,
  `TestBytescanMatchers`).
- **2026-12-07 — the fingerprint of a rule set.** The fingerprint by which
  a scanner of the [production mode](production-mode.md#generated-code-and-the-fingerprint)
  finds its generated code is a cryptographic hash of the node graph of each
  rule (the kind of each node, its parts in order, the bounds of a counted
  repetition), the parameters of each primitive, each class by its answers
  for the 256 runes U+0000 to U+00FF, the order of the rules, their token
  types, and the version of the format of the generated code. A literal that
  ignores case enters by the runes that match each of its runes. The version
  of the generator does not enter. A class that a caller supplies is covered,
  under practice 6. A rule set that the fingerprint cannot describe exactly
  has none, and its scanner uses the VM. The owner accepted the proposal of
  the specification, in the words "Accept the proposal", over a narrower
  answer that leaves a caller's class to the VM and over deciding later.
  **Current contract:** `rules/core` computes the fingerprint, and a scanner
  on a byte cursor finds its generated code by it
  ([production mode](production-mode.md#generated-code-and-the-fingerprint)).
  Closes question 34; see
  [Closed design questions](#closed-design-questions).
- **2026-12-06 — the build tag `bytescan_vm`.** The build tag that forces
  the VM in the [production mode](production-mode.md#turning-it-off) is
  named `bytescan_vm`. The owner had said `debug` on 2026-12-02 and then
  considered `vm` and `bvm`. A build tag applies to every package of a
  build, so the owner chose a name with the module in it, in the words
  "okay bytescan_vm": it cannot switch another dependency, and it explains
  itself in a build command. This settles the name that decision 4 of the
  entry below left open. **Current contract:** the tag sets the default of
  the run-time switch `matcher.UseVM`
  ([production mode](production-mode.md#turning-it-off)). Closes question
  33; see
  [Closed design questions](#closed-design-questions).
- **2026-12-06 — the lean path looks back through a window.** On a stream,
  the lean path of the [production mode](production-mode.md#the-lean-path)
  keeps a look-back window that the consumer sets: the last bytes before the
  position, within which the consumer may go back. The owner proposed it in
  the words "we should be able to configure it [...] we should make it
  optional. Some people will use look back and some others won't need it."
  The default window is zero, in the words "Zero by default": a stream is
  then read forward only, and a scan that never goes back pays nothing for
  the window. A return past the window is an error, never a wrong token.
  **Intended capability:** nothing of it is built. Closes question 32; see
  [Closed design questions](#closed-design-questions).
- **2026-12-06 — a production mode: generated code beside the VM.** After two
  measurement spikes, the owner accepted seven decisions together, in the
  words "all sounds good". They set a direction. **Current contract** for
  the matcher path, which is built with its fingerprint, its switches and its
  counters; the lean path is an **Intended capability**. The
  [production mode](production-mode.md) says which statement is which.
  1. **Generated code is a second mode beside the VM.** Principle 1 stays as
     it is and keeps describing the VM. The VM is the reference: generated
     code for a rule set must give the tokens that the VM gives for it. This
     does not reverse the decision of 2026-11-23 below: no form of the table
     compiler bypasses the VM, and form B is still not built. It takes up
     the later direction that the owner recorded on that day, to precompile
     rules into automata. The rules stay composed as they are today
     (owner, 2026-12-02: keep that pattern and generate optimized code from
     it).
  2. **Two paths.** First, a generated matcher behind the scanner API of
     today, with no change for a consumer. Second, a lean token path for a
     text in memory, as a smaller API that a consumer opts in to.
  3. **Generated code is committed** in the package that defines the rules,
     and `go generate` writes it. A fingerprint of the rule set guards it: a
     scanner whose rules do not match the fingerprint uses the VM.
  4. **A scanner finds its generated code by that fingerprint,** so consumer
     code does not change. A build tag and a run-time switch force the VM,
     and both paths stay compiled so that tests can compare them. The name
     of the tag is not decided.
  5. **Core rules only, in a first version.** A rule set with a rule that
     `rules/core` did not build uses the VM.
  6. **A first version covers byte cursors and pure core rules without
     lookahead.** Every other case uses the VM, with the same tokens.
     Whether the lean path reads a stream and reports lines is open until it
     is measured.
  7. **The generated paths get counters of their own.** The existing engine
     counters keep their meaning.

  The measurements behind these decisions are internal reports, which the
  release does not export. The design that follows from this entry is the
  [production mode](production-mode.md).
- **2026-11-23 — practice 6 on classes.** The owner adopted, in the words
  "Adopt practice 6 (Recommended)", the rule that a class gives the same
  answer for the same rune and has no side effect. A class is a set of runes
  given to a `rules/core` rule, including any predicate that the caller
  supplies. The form A table of the [table compiler](table-compiler.md) may
  ask a class about a rune once and reuse the answer on that basis. Nothing
  checks the rule at run time. See
  [practice 6](../rule-authoring.md#practice-6-progress-and-purity) and the
  *Classes* item of
  [Composition and ambiguity](composition.md#composition-and-ambiguity).
- **2026-11-23 — the table compiler: form A, and no bypass of the VM.** The
  owner made two decisions on the [table compiler](table-compiler.md).
  1. **Build form A**, in the words "Yes, keep form A": a table inside
     each pure core rule of `rules/core`. The tabled rule stays a
     `bytescan.Rule` that the VM calls, so form A keeps the five principles.
  2. **No form of the compiler bypasses the VM**, in the words "I don't think
     bypassing the VM is a good architectural decision right now. [...] One
     of the core things we are offering is that people will be able to write
     rules as Go functions." Form B, one table for the whole rule set of a
     scanner, is not built, and principle 1 stays as it is.
  The owner also recorded a later direction that is not part of this
  decision: "We might be able to precompile rules at some point by using the
  AST package and converting rules into automations, but not right now."
  Form A was an Intended capability while it was being built. It is built
  now and is a Current contract; see the
  [table compiler](table-compiler.md). Closes question 31; see
  [Closed design questions](#closed-design-questions).
- **2026-11-22 — the name of the table compiler design.** The owner chose,
  in the words "Yes, table-compiler.md", the file
  `docs/specs/table-compiler.md` for the design. Whether to build it, and in
  which form, stayed open as question 31 until the owner decisions of
  2026-11-23 above.
- **2026-11-21 — the lean read path between the scanner and the cursor.**
  The owner chose, in the words "Internal hook package", how the scanner
  reads the cursor's buffer without one `ReadLocatedRune` per rune. A new
  package `internal/leanread` imports only the standard library and defines
  the interface and a hook. A normal-build file of `cursor` registers an
  unexported adapter in `init`, as the counters hook does. No exported name
  is added to `cursor` or to the root package. The Independence section of
  the cursor specification and the allowed set of `TestImportIndependence`
  allow `cursor` to import this one internal package, and nothing else. A new
  exported method, a bulk `Read` and `//go:linkname` were not taken. Current
  contract; see [Independence](cursor.md#independence).
- **2026-11-20 — the outside references.** The owner approved, in the words
  "Approve as proposed", two outside references for the baseline report: a
  separate benchmark `BenchmarkReference/<case>/<tool>` with the tools
  `textscanner` (`text/scanner`) and `regexp` (one anchored alternation of
  the token classes of the case, with `Longest`); the raw files
  `<case>-ref-<tool>.txt`; the text cases `json`, `code`, `stream` and
  `large`, without `slip`; the 5 percent floor and the rerun rule as for the
  lanes; and a table "Outside references" in each text case of the report,
  with a fixed paragraph on what each tool does and does not do. The
  references are not lanes. The JSON case later added the standard library's
  streaming decoder. See [The outside references](measurement.md#the-outside-references)
  for the current contract.
- **2026-11-20 — the names and the format of the statelex report.** The
  owner approved, in the words "Approve as proposed", the benchmark
  `BenchmarkEdit/<set>/<shape>/<size>` in a test file of `statelex`, its sets,
  shapes and sizes, the metrics `removed-tokens/op`, `inserted-tokens/op`,
  `copied-bytes/op`, `visited-tokens/op` and `relexed-bytes/op`, one lane
  (`control`), `-test.benchtime 200ms`, the raw files
  `<set>-<shape>-<size>-control.txt`, and one table for each set and shape
  with one row for each size and no rate in MB/s. Current contract; see
  [The statelex report](measurement.md#the-statelex-report).
- **2026-11-20 — the names of the harness, and the floor of the spread.**
  The owner made two decisions for the harness in `internal/bench`.
  1. **The names and the formats**, in the words "Approve all": `bench.Main`,
     `BenchmarkCase/<case>` with the test flag `-lane`, the runner flags
     `-kind`, `-out`, `-runs` and `-cases`, the raw files
     `<case>-<lane>.txt` with `superseded/` and one `lane:` line for each
     run, the corpus file names, the label "no interval (∞)", and scanners
     without `bufio` and without the per-token guard.
  2. **The resolution floor**, in the words "5% resolution floor": the
     reported spread of a lane is the larger of `benchstat`'s 95 percent
     interval and 5 percent of the median. No difference under 5 percent is
     claimed between reports. The rerun rule keeps using the interval.
  Current contract; see
  [The packages and the names](measurement.md#the-packages-and-the-names)
  and [Runs, the estimator and the spread](measurement.md#runs-the-estimator-and-the-spread).
- **2026-11-20 — the names of the meter constructors and counts.** The owner
  approved, in the words "Approve as is",
  `func NewReader(r io.Reader, c *Counts) *Reader`,
  `func NewSource(src bytescan.Source, c *Counts) *Source`, and the `uint64`
  fields `Bytes`, `Reads`, `Tokens` and `TokenBytes` of `meter.Counts`. The
  two wrappers share one `*Counts` that the caller owns. Current contract; see
  [The packages and the names](measurement.md#the-packages-and-the-names).
- **2026-11-19 — the measurement method.** The owner made six decisions for
  measuring how fast bytescan reads and lexes. All of it is built and a
  Current contract; see [Measurement](measurement.md).
  1. **The reference cases.** Five cases: `json`, a real document
     (`golang_source.json` from the Go source tree, read twice); `code`, the
     hand-written rules of `BenchmarkComplexTokens` over generated SQL-like
     code (token-dense); `slip`, SLIP, not MPEG-TS, over a generated stream;
     `stream`, the `streamtest` line stream of 64 MiB, generated before the
     timer; `large`, four tokens of 1 MiB. The sizes and sources are in
     [The reference cases](measurement.md#the-reference-cases).
  2. **The baseline machine.** The shared runner, with the spread reported
     next to every value.
  3. **The build tag.** `bench`, with the file pair `counters_on.go` and
     `counters_off.go` in each package that counts. The owner accepted the
     risk that a program built with its own `-tags bench` also builds the
     counters.
  4. **The packages and the names.** Three packages under `internal/`:
     `internal/meter` (the wrappers), `internal/counters` (the snapshot types,
     read through functions that only the tagged files set) and
     `internal/bench` (the harness, the corpus and the runner
     `cmd/benchreport`), with the type and function names that
     [The packages and the names](measurement.md#the-packages-and-the-names)
     gives. The rate function is
     `func Rates(c Counts, elapsed time.Duration) (Throughput, error)`, and
     `meter.Throughput` has the `float64` fields `BytesPerSecond` and
     `TokensPerSecond`.
  5. **The counters.** Fourteen engine counters, eight in the scanner and six
     in the cursor; the ratios are derived in the report, not counted. The
     calls inside an opaque rule are measured with `pprof`.
  6. **The report format.** Markdown in `internal-docs/benchmarks/` with the
     raw output of every lane beside it; rates in MB/s (10^6 bytes per
     second); 10 interleaved runs per lane; the median and its 95 percent
     interval; a spread limit of 5 percent, one rerun with 20 runs, then
     "inconclusive". No measured number goes into a public document.
- **2026-11-19 — where an empty change sits.** An edit that changes no
  token, such as case A24, gives an empty change. It sits where the trim at
  the start and the trim at the end meet: `Start`, `OldEnd` and `NewEnd` are
  equal there, and `Shift()` is 0. The owner recorded the behavior of the
  code; no code changed. Current contract; see
  [What the change contains](resumable-lexing.md#what-the-change-contains).
- **2026-11-18 — the internal error of the lexer with state.** A broken
  engine invariant during a re-lex returns an error that wraps the existing
  `bytescan.ErrInternal`. The owner added no exported name for it. Every
  later call that can fail returns the same error. This answers the point of
  question 29 that was left open. Current contract; see
  [Errors](resumable-lexing.md#errors).
- **2026-11-18 — the questions of the lexer with state.** The owner answered
  questions 17, 23, 24, 25, 26, 28 and 29 and approved the names and
  signatures that [Resumable lexing](resumable-lexing.md#the-lexer-with-state)
  gives for them: the package `statelex`; one constructor that takes a
  `modes.ModeSet`; one edit for each call, at character boundaries, with any
  bytes; a complete change value that lists the removed and the inserted
  tokens; a trim by type, range and bytes; the end of the held text as the
  end of input; five queries and two position conversions; no option that
  can fail a re-lex. The owner deferred question 27. When the owner decided,
  all of it was Intended capability. It is a Current contract. Closes
  questions 17, 23, 24, 25, 26, 28 and 29; see [Closed design questions](#closed-design-questions).
- **2026-11-18 — the engine questions of resumable lexing.** The owner
  answered questions 16, 18, 19, 20, 21 and 30 and approved the names and
  signatures that [Resumable lexing](resumable-lexing.md) gives for them:
  "need more input" is a sentinel from the source; a second scanner method
  returns the lookahead record; a scan restarts with positions from the
  restart point and two start flags; the flags are part of the sync test;
  the rules carry the mode actions; the lexer with state is an optional
  package of this module, built after the engine pieces, with balanced trees
  inside. When the owner decided, all of it was Intended capability. It is a
  Current contract. Closes
  questions 16, 18, 19, 20, 21 and 30; see
  [Closed design questions](#closed-design-questions).
- **2026-11-18 — resumable lexing and the lexer with state.** The lexer state
  for text that changes after it was lexed is bytescan's job; handling the
  document (undo, lines, display) is not. Three layers: the engine, unchanged,
  so a stream consumer pays nothing; pure rule definitions; and an optional
  lexer with state that holds its own copy of the text and accepts requests to
  change ranges that were already lexed. A re-lex restarts at a token boundary.
  A scanner reports "need more input" as a distinct signal. bytescan defines
  the mode state as a stack of mode names. One edit gives one change message:
  the removed tokens, the inserted tokens, and the shift of everything after.
  This decision approved no API (the answers above approved some names).
  When the owner decided, all of it was Intended capability. It is a Current
  contract since the package `statelex` was built. See
  [Resumable lexing](resumable-lexing.md).
- **2026-11-17 — the cursor moves into bytescan.** The cursor of
  `github.com/xiam/textreader` becomes the package `github.com/xiam/bytescan/cursor`
  (type `cursor.Reader`, was `TextReader`), which imports only the standard
  library. bytescan uses it instead of textreader from v0.4.0.
- **2026-11-16 — the byte-exact cursor.** Option A: a byte mode in the cursor,
  then a switch of `bytesource` to it. Done: `bytesource.NewCursor` returns
  `cursor.NewByteReader`; see [Byte reads](layers.md#byte-reads-bytesource).
- **2026-11-16 — positioning.** The project reads streams of data and
  classifies what it finds, for text and binary data alike; parsing is out of
  scope. See [Purpose and scope](core-contract.md#purpose-and-scope).
- **2026-11-13 — composition and ambiguity.** Leftmost-longest inside a
  composed rule, registration-order ties between registered rules, delayed
  acceptance with one terminal pushback chain. Closes question 8. The contract
  is [Composition and ambiguity](composition.md#composition-and-ambiguity).
- **2026-11-12 — rule panics.** The VM recovers a rule's panic and retires that
  rule for the current token, as for `StateReject`, and does not report the
  panic value. It replaces the earlier contract, under which the panic
  propagated out of `Next` and a consumer had to `recover` around its own
  call. Closes question 7. The contract is
  [Panics](rule-vm-contract.md#panics).
- **2026-11-12 — the five VM design principles.** See
  [VM design principles](#vm-design-principles).

### Closed design questions

- <a name="question-7"></a>**7. Panic isolation** — closed by the owner decision of 2026-11-12 above.
  ([Panics](rule-vm-contract.md#panics))

- <a name="question-8"></a>**8. Composition and ambiguity** — closed by the owner decision of
  2026-11-13 above.
  ([Composition and ambiguity](composition.md#composition-and-ambiguity))

- <a name="question-9"></a>**9. State ownership and reset** — closed by principle 1. **Reconciled with
  principle 1.** A composed rule owns its internal state, and it carries that
  state in the `Rule` values it returns. The VM holds none of it and resets
  every rule to its registered `Rule` before each token. A composed rule must
  fit that model; the option of changing the model is closed. State that must
  survive from one token to the next lives above `Next()`, as for lexical
  modes. ([Composition and ambiguity](composition.md#composition-and-ambiguity),
  [Lexical modes](layers.md#lexical-modes-modes))

- <a name="question-11"></a>**11. Synthetic-token and progress semantics** — closed by what shipped
  (the `Source` filters). The VM never emits a zero-width or synthetic token:
  it refuses a zero-length match (principle 2) and reports only what a rule matched
  (principle 4), so every token `Next()` returns covers a non-empty source
  range. A synthetic token comes from a layer above `Next()`:
  `NewEmptyToken` builds one with no text at a position, and a filter inserts
  it. ([Filters](layers.md#filters))

- <a name="question-12"></a>**12. Core/extension seam** — closed by what shipped
  (the `Source` filters and the `modes` driver). The seam for language-specific
  policies that are not about recognizing text, such as indentation, is a
  `Source` layered above `Next()`: a filter or a driver.
  ([Core/extension boundary](layers.md#coreextension-boundary))

- <a name="question-13"></a>**13. `\r\n` post-sequence line/column** — closed: the cursor's positions
  after `\r\n` and after a lone `\r` are Current contract, pinned by
  `TestCodeNewlinePositions`. Whether the toolkit promises them independently
  of the cursor stays open as question 5.
  ([Line and column conventions](consumer-contract.md#line-and-column-conventions))

- <a name="question-16"></a>**16. Complete tokens and the true end of input** — closed by the
  owner decision of 2026-11-18 above. A source that has no input now returns
  the sentinel `cursor.ErrMoreInput`; `io.EOF` stays the true end. `Next`
  returns the same value, not wrapped (`bytescan.ErrMoreInput` is a second
  name for it). A token is complete when the rules decided it before the
  available input ran out; the unfinished token is not returned and is lexed
  again from its start. Current contract.
  ([Need more input](resumable-lexing.md#need-more-input))

- <a name="question-17"></a>**17. The end of the held text** — closed by the owner decision of
  2026-11-18 above. At the end of its text, the lexer with state shows the
  rules the end of input, always, so every byte belongs to a token. A REPL
  sees an open construct through `ModeAtEnd` and `Unfinished`. Current
  contract, for the end of input and for the two queries.
  ([The end of the held text](resumable-lexing.md#the-end-of-the-held-text))

- <a name="question-18"></a>**18. Positional flags at a restart and at a sync point** — closed by
  the owner decision of 2026-11-18 above. A restart receives its flags from
  `cursor.Start` (question 19). A boundary is a sync point only when the BOF
  and BOL flags of its first symbol are the same in the old and the new
  text; the flags are computed from the text, and nothing is stored for each
  token. Current contract.
  ([Why the sync test is exact](resumable-lexing.md#why-the-sync-test-is-exact))

- <a name="question-19"></a>**19. Starting a scan at a position and in a state** — closed by the
  owner decision of 2026-11-18 above. `cursor.Reader.ResetStart` resets the
  cursor onto the text from a position; the scan reports positions from the
  restart point, and `cursor.Start` carries the two facts that a rule can see
  there (`InText`, `LineStart`). The lexer with state adds the restart offset
  to byte offsets. The scanner reads the start through `cursor.Reader.Start`
  (owner decision, 2026-11-18).
  The mode state of the start comes from question 21, a Current contract.
  Current contract for the position and the flags; a restart in a given mode
  state is a Current contract (`TestStartInsidePushedMode`).
  ([Starting a scan in the middle](resumable-lexing.md#starting-a-scan-in-the-middle),
  [Cursor contract](cursor.md))

- <a name="question-20"></a>**20. The lookahead record** — closed by the owner decision of
  2026-11-18 above. `Scanner.NextLookahead` returns the token and a
  `Lookahead` value: the bytes shown to the rules after the end of the token
  (`After`) and whether the rules were shown the end of input (`ReadEnd`).
  `Next`, `Token` and `Source` do not change. Current contract.
  ([The lookahead record](resumable-lexing.md#the-lookahead-record))

- <a name="question-21"></a>**21. The mode stack and the `modes` package** — closed by the owner
  decision of 2026-11-18 above. A `modes.ModeSet` holds named modes; each rule
  of a mode carries its action (`Rule` stays, `Push` pushes a mode, `Pop`
  pops). A pop of the last mode does nothing. `modes.Stack` is an opaque value
  with `Top`, `Len` and `Equal`. `Driver`, `SwitchFunc` and `Cache` do not
  change. Current contract (`modes.ModeSet`, `modes.StackDriver`;
  `TestRuleSetB`, `TestStackDriverPopLastMode`).
  ([The mode state](resumable-lexing.md#the-mode-state),
  [Lexical modes](layers.md#lexical-modes-modes))

- <a name="question-23"></a>**23. The edit request, the change, the constructor and the names** —
  closed by the owner decision of 2026-11-18 above. Package `statelex`.
  `New(ms *modes.ModeSet)` builds an empty lexer, and reads the definitions
  through a bridge that is not exported. `Apply(e Edit)` takes one edit and
  returns one `Change`, a complete value with `Start`, `OldEnd`, `NewEnd`,
  `Removed`, `Inserted` and the method `Shift`. A `Token` is a type and a
  byte range, with no mode state. `Insert`, `Delete` and `SetText` are the
  conveniences. Current contract for a set with one
  mode and for a set of several modes.
  ([The constructor](resumable-lexing.md#the-constructor),
  [The edit request](resumable-lexing.md#the-edit-request),
  [The change message](resumable-lexing.md#the-change-message))

- <a name="question-24"></a>**24. Which tokens count as unchanged in a change** — closed by the
  owner decision of 2026-11-18 above. A token at either end of the re-lexed
  run is left out when the old and the new token have the same type, the
  same range (moved by `d` at the end) and the same bytes. The trim at the
  start does not stop at the edit. Current contract.
  ([What the change contains](resumable-lexing.md#what-the-change-contains))

- <a name="question-25"></a>**25. Lines, columns and rune offsets after an edit** — closed by the
  owner decision of 2026-11-18 above. The rope keeps newline and rune counts
  in each node; `Position` and `Offset` convert between a byte offset and a
  line and rune column in O(log n). No token stores a coordinate. UTF-16
  columns are not part of this milestone. Current contract.
  ([Lines, columns and rune offsets](resumable-lexing.md#lines-columns-and-rune-offsets))

- <a name="question-26"></a>**26. Edit units** — closed by the owner decision of 2026-11-18
  above. An edit uses byte offsets. `Apply` refuses with `ErrSplitRune`, and
  changes nothing, an edit whose start or end falls inside a valid UTF-8
  character; the owner: "I don't see a reason why to split Unicode
  characters. That is usually not expected anywhere." The new bytes may be
  any bytes, invalid UTF-8 included. Step 1 of the re-lex has a clause for
  broken bytes before the edit. Current contract.
  ([The edit request](resumable-lexing.md#the-edit-request),
  [The four steps](resumable-lexing.md#the-four-steps))

- <a name="question-28"></a>**28. Reading the lexer state** — closed by the owner decision of
  2026-11-18 above. `Len`, `Text`, `Tokens`, `ModeAtEnd` and `Unfinished`; a
  range is clipped and a query never fails. A query for the token or the mode
  state at an offset is not part of this milestone. Current contract.
  ([The queries](resumable-lexing.md#the-queries))

- <a name="question-29"></a>**29. Errors while re-lexing** — closed by the owner decision of
  2026-11-18 above. The lexer takes no scanner option that can fail a token.
  `ErrRange` and `ErrSplitRune` change nothing. `New` checks the mode set. An
  internal error makes every later call that can fail return it; it wraps
  `bytescan.ErrInternal` (the owner decision on the internal error above).
  Current contract.
  ([Errors](resumable-lexing.md#errors))

- <a name="question-30"></a>**30. Packaging, the token store and the build order** — closed by
  the owner decision of 2026-11-18 above. The lexer with state is an optional
  package of this module (`statelex`, question 23), which the core never
  imports. It is built after the four engine pieces. It holds the text in a
  rope and the tokens in a balanced tree with summed lengths and the furthest
  reach, not visible in the API. Current contract.
  ([Scope and layers](resumable-lexing.md#scope-and-layers),
  [The lexer with state](resumable-lexing.md#the-lexer-with-state))

- <a name="question-31"></a>**31. A table for pure core rules** — closed by
  the owner decisions of 2026-11-23 above. Form A, one table for each pure
  core rule inside `rules/core`, is built and is a Current contract; the VM
  still calls every registered rule. No form of the compiler bypasses the
  VM, so form B, one table for the whole rule set of a scanner, is not
  built. Classes give the same answer for the same rune (practice 6).
  ([Table compiler](table-compiler.md))
- <a name="question-32"></a>**32. A return to an earlier offset on a stream, in the lean path** —
  closed by the owner decision of 2026-12-06 above. The lean path keeps a
  look-back window that the consumer sets, zero by default, and a return
  past it is an error. A consumer that goes back without a bound holds its
  text in memory, or uses the matcher path, which keeps the checkpoints of
  the cursor. ([Production mode](production-mode.md#the-lean-path))
- <a name="question-33"></a>**33. The name of the build tag that forces the VM** — closed by the
  owner decision of 2026-12-06 above: `bytescan_vm`. The tag selects a
  default only; both paths stay compiled.
  ([Production mode](production-mode.md#turning-it-off))
- <a name="question-34"></a>**34. The fingerprint of a rule set** — closed by
  the owner decision of 2026-12-07 above. It is a cryptographic hash of the
  structure of each rule, the parameters of each primitive, each class by its
  answers for the runes U+0000 to U+00FF, the order of the rules, their token
  types and the version of the format of the generated code; not the version
  of the generator. A class that a caller supplies enters by its answers, as
  a class of `rules/core` does.
  ([Production mode](production-mode.md#generated-code-and-the-fingerprint))
- <a name="question-36"></a>**36. The shape of the lean API** — closed by
  the owner decision of 2026-12-30 above. Byte mode is the only fast mode; a
  scanner can be set to a new text without an allocation; the per-token size
  limit is in the first version; and the first version is for a text in
  memory under `exp/` (`exp/lean`), with calls that a stream version can
  share. Names and signatures in `exp/` stay changeable.
  ([Production mode](production-mode.md#the-lean-path))

### Known deviations

A **Known deviation** is current behaviour that breaks a design principle,
with its fix status; a consumer must not rely on one. The engine has none at
`master`. This list audited the engine against the five principles. It was
first written against v0.2.3, where KD-1, KD-2, KD-3, and KD-4 deviated.
Release v0.2.4 fixed them. Every entry now conforms and is kept as history; the
current behaviour is specified at the link of each entry.

- <a name="kd-1"></a>**KD-1. A `State` outside the four constants.** Conforms to principles 2
  and 3 since v0.2.4. In v0.2.3 the VM panicked here, with the consequences
  that KD-2 records for a rule's own panic in v0.2.3. Now:
  [Rule states and pushback](rule-vm-contract.md#rule-states-and-pushback).

- <a name="kd-2"></a>**KD-2. A rule that panics.** Conforms to principles 3 and 4 since v0.2.4.
  In v0.2.3 the panic propagated out of `Next()` without running `abandon`, so
  a caller that recovered found the symbols read before the panic lost and the
  in-flight checkpoint orphaned on the next `Next()`. The probe that showed it
  is now `TestPanicLeavesScannerUsable`, inverted. Now:
  [Panics](rule-vm-contract.md#panics).

- <a name="kd-3"></a>**KD-3. A rule that accepts the synthetic EOF symbol while a sibling rule
  has a valid match.** Conforms to principles 2 and 3 since v0.2.4. In v0.2.3
  the token failed for every rule, on every retry. Now:
  [EOF handling](rule-vm-contract.md#eof-handling).

- <a name="kd-4"></a>**KD-4. A rule still active at the end of input while a sibling rule has a
  valid match.** Conforms to principles 2 and 3 since v0.2.4. In v0.2.3 the
  token failed for every rule, on every retry. Now:
  [EOF handling](rule-vm-contract.md#eof-handling).

- <a name="kd-5"></a>**KD-5. A pushback chain that ends in `StateContinue` or in a non-nil
  `next` with `StateAccept`.** Conforms to principles 1 and 5; the ending is
  unsupported. The VM forgets the pushback count at the end of the step, so the
  symbols pushed back are shown to the rule again and later match lengths do
  not account for them. Remembering the count across steps would itself break
  principle 1. Now: the chain endings under
  [Rule states and pushback](rule-vm-contract.md#rule-states-and-pushback).

- <a name="kd-6"></a>**KD-6. `(nil, StateContinue)`.** Conforms to principles 2 and 3: the VM
  retires the rule. Now:
  [Rule states and pushback](rule-vm-contract.md#rule-states-and-pushback).

- <a name="kd-7"></a>**KD-7. The fields of `rulesProcessor`, `ruleState`, and `Scanner`.**
  Conform to principle 1. Each field is either per-token stack or bookkeeping,
  which `Reset` restores before the next token, or a field that persists across
  tokens and holds nothing on a rule's behalf. Now:
  [principle 1](#principle-1-stateless-stack-model).

- <a name="kd-8"></a>**KD-8. The two places where the VM chooses a type itself.** Conform to
  principle 4: `UNKNOWN` when no rule matches and `UNKNOWN` on a zero-length
  match. Now: [principle 4](#principle-4-the-vm-only-reports-matches).
