# Resources and streams

Part of the [core contract](core-contract.md). Statuses follow the
[status convention](core-contract.md#status-convention).

This document covers when a scanner commits a token on a stream, what input
and memory it retains, how to bound that retention, and what is safe to call
from several goroutines.

## Contents

- [Speculative lookahead limits](#speculative-lookahead-limits)
  - [A scanner over a shared cursor](#a-scanner-over-a-shared-cursor)
  - [Memory held by an open token](#memory-held-by-an-open-token)
  - [A longer branch without a bound](#a-longer-branch-without-a-bound)
- [Partial input and commitment](#partial-input-and-commitment)
- [Long-running streams](#long-running-streams)
- [Concurrency boundaries](#concurrency-boundaries)

## Speculative lookahead limits

**Current contract.** A positive `WithMaxTokenBytes(n)` gives each scanner a
byte budget for one token attempt. The default is unbounded. The budget
counts source bytes from the token start through every symbol read while
deciding the match, including lookahead. Lookahead is input read to decide
if a rule matches or whether a longer match can win. Those bytes count even
when they fall beyond the returned token. When the scanner detects that
its budget has been exceeded, `Next` returns a nil token and an error
matching both `ErrTokenTooLarge` and `cursor.ErrRetentionExceeded`. The
logical cursor returns to the token start. See
[returned-error rollback](rule-vm-contract.md#returned-error-rollback).

`NewWithOptions` also sizes its cursor's retention budget to fit the
context window plus an attempt within the scanner's byte budget. The cursor
checks its own budget before handing a symbol to the scanner. Even with
`NewWithOptions`, the next rune may exceed the cursor's remaining budget
when previous tokens fill the context window. If the cursor fails first,
`Next` returns a nil token and an error matching
`cursor.ErrRetentionExceeded` alone. The logical cursor returns to the
token start in either case.

With `strings`, `bytescan` and `rules/core` imported, the following scanner
matches the entire run as one token.

```go
sc := bytescan.NewWithOptions(strings.NewReader("éé"), bytescan.WithMaxTokenBytes(4))
sc.MustAddRule("WORD", core.RuneRun(core.RuneSet("é")))
tok, err := sc.Next() // tok.Text() is "éé", err is nil
```

Each `é` occupies two UTF-8 bytes. With a budget of three, the same call
returns a nil token and an error matching `ErrTokenTooLarge` instead of
returning the first rune as a partial token.

**Evidence.** `TestScannerMaxTokenBytes` checks a four-byte UTF-8 token at
budgets of four and three, including both error identities on failure.
It also checks the cursor error after three one-byte tokens fill the context
window and the next rune needs two bytes under a one-byte scanner limit.
`TestScannerMaxTokenBytesAcrossWindow` checks consecutive one-byte tokens
under a one-byte bound. `TestScannerRetentionFailureConsumesNothing` and
`TestScannerErrorIdentities` cover rollback and error identity.

### A scanner over a shared cursor

**Current contract.** `NewWithCursor(c)` has no per-token bound.
`NewWithCursorOptions(c, opts...)` accepts `WithMaxTokenBytes(n)` with the
same lookahead, error and rollback behavior as `NewWithOptions`. Scanners
sharing one cursor can each set their own per-token bound.

The cursor's retention budget (`cursor.WithMaxRetained`) limits the bytes
between the oldest active checkpoint and the logical cursor. The caller
sets this shared budget when creating the cursor. Context-window
checkpoints held by an idle scanner count until it calls `Release`. If
this budget is exhausted first, `Next` fails with
`cursor.ErrRetentionExceeded` from the cursor. `ErrTokenTooLarge` identifies
the scanner's per-token limit.

**Evidence.** `TestScannerNewWithCursorOptionsMaxTokenBytes` (a 100-byte run over
an unbounded cursor fails under `WithMaxTokenBytes(16)` and consumes nothing, and
is one token under `NewWithCursor`; under a cursor budget of 8 bytes and a
bound of 64 the cursor's budget fails the token first);
`TestScannerSharedCursorPerScannerMaxTokenBytes`
(two scanners on one cursor with bounds 4 and 16 each fail only past their own
bound); the compile-time assertion in `tests/cursor_test.go` that
`NewWithCursor` is a `func(bytescan.Cursor) *bytescan.Scanner`.

### Memory held by an open token

**Current contract.** A scanner holds memory in proportion to its longest open
token. The rule stack holds one packed entry per rune read for the token, half
the size of a `Symbol` (`rulesProcessor.buf`; `TestStackKeepsEverySymbol`),
and the cursor retains the token's input. So the live heap grows linearly with
the bytes of the open token. The stack is the only copy of the symbols of the
open token (see
[principle 1](design-principles.md#principle-1-stateless-stack-model)). Over a
`*cursor.Reader` the scanner also keeps the symbols that the rules were shown
past the end of the last committed token (`Scanner.carry`), one `Symbol` per
rune; the slice keeps the capacity of the longest such overshoot.
A rule whose read-ahead can be rejected (`base.Quoted`,
`base.QuotedMultiline`, `base.Raw`, `base.RawMultiline`, `base.BlockComment`,
`base.Decimal`, `base.Float`) can make the scanner read a long run more than
once. The rule reads to the end of the run and rejects it, a shorter token
commits, and the next token reads the rest of the run again.

**Evidence.** `TestOpenTokenLiveHeap` (live heap at the last rune of a 1 MiB
open `base.Quoted` token is at most `openTokenLivePerByte` bytes per input
byte, the measured value plus 20%); `TestSymbolSize` (`unsafe.Sizeof(Symbol{})` is at most 8).

**Not a contract.** The peak heap, while the stack grows, is higher than the
live heap. No committed test bounds the peak; only the live-heap ceiling of
1 MiB above is pinned.

### A longer branch without a bound

**Current contract.** A rule built as in
[Lookahead combined with a longer match](rule-vm-contract.md#lookahead-combined-with-a-longer-match)
settles only when every longer branch is dead. If a longer branch can stay
alive without bound, as `ab.*z` can, the rule reads ahead to the end of input,
or to the first symbol that ends that branch, before the token settles. It does
so even when the final match is short. This cost comes from longest-match
semantics, not from the construction.

- **Worst case: quadratic over repeated tokens.** When every token of a
  repeated-token family reads ahead to the end of input, the total work is
  quadratic in the input length. This is a worst case, not the cost for every
  input: a token whose longer branch dies early reads only that far.
- **Byte bound.** When the scanner detects that bytes scanned so far exceed
  `n` under `WithMaxTokenBytes(n)` while a longer candidate is active,
  `Next` fails even when a shorter match has already been accepted. It
  returns a nil token and an error matching both `ErrTokenTooLarge` and
  `cursor.ErrRetentionExceeded`. The cursor stays at the token start on the
  failure and on a retry with the same input and settings.

**Evidence.** `TestLookaheadUnboundedReadAheadHitsByteBound` checks
`ab(?=c)|ab.*z` under `WithMaxTokenBytes(64)` on 65 bytes that start with
`abc`. With a separate `ab` rule already accepted, two calls to `Next`
fail with both error identities and leave the cursor at the token start.
On 64 bytes, and on the 65 bytes with the default unbounded scanner, the
lookahead rule returns `MATCH "ab"` as its first token.

**Recorded measurement, not a contract.** Under `ab(?=c)|ab.*z` on repeated
`abc`, every `ab` token reads to the end of input. On 30, 300, and 3,000 bytes
the rule was called 341, 30,401, and 3,004,001 times; 155, 15,050, and
1,500,500 of those calls returned `StatePushBack`. The counts came from a
probe that wrapped the rule of
`TestLookaheadUnboundedReadAheadHitsByteBound` in a call counter; no committed
test reproduces them.

## Partial input and commitment

**Current contract.** The scanner commits when all candidate rules have
retired. It selects the longest recorded match, breaking equal-length ties
in registration order, and advances to the end of that match. Any bytes read
beyond that end are available to the next token. See
[token commitment](composition.md#token-commitment).

If the scanner still needs a symbol when the source returns
`cursor.ErrMoreInput`, `Next` returns a nil token and `bytescan.ErrMoreInput`
itself. Any recorded match stays pending while a rule is still active. More
input can produce a longer match or resolve a tie at the same length, for
example when an earlier rule needs to see one more symbol as lookahead.

During a pause, the cursor holds an incomplete UTF-8 sequence for the next
read. A terminal read error can also end the wait for a continuation byte.
The cursor serves its buffered input first, so it can decode an incomplete
sequence as a replacement rune before reporting the sticky source error.
Upon reaching true `io.EOF`, the scanner shows the rules the EOF symbol and
settles any pending decision. At EOF with no input left to consume, `Next`
returns a nil token and `io.EOF`.

The in-flight checkpoint pins the input read during the attempt, including
lookahead. A pause rewinds to the start of the unfinished token and releases
that checkpoint. The next call starts the rules again, replaying retained
input before asking the source for new bytes. Repeated pauses leave the
logical position at the token start and produce no duplicate tokens. A
failed call also returns no token and consumes nothing from the logical
cursor. An underlying read error is sticky and is reproduced by replay. See
[returned-error rollback](rule-vm-contract.md#returned-error-rollback) and
[cursor replay and retention](cursor.md#checkpoints-and-replay).

With `cursor.Reader`, the oldest live checkpoint sets the retention floor.
The reader keeps the bytes from that mark onward. Releasing the in-flight
checkpoint on a pause or failure leaves earlier checkpoints in force. The
scanner advances its context window on a successful token commit.
`Scanner.Release` drops the scanner's retained context.

**Evidence.** `TestMoreInputTokenCommitment` compares whole reads, single-byte
reads and repeated pauses, including a split UTF-8 character, equal-length
matches and EOF. `TestMoreInputLookaheadTie` checks a tie decided after a
pause. `TestMoreInputUTF8ThenReadError` checks buffered input and a terminal
source error after a pause. `TestMoreInputMaxTokenBytes` checks a retention
failure while replaying a paused token. `TestScannerContextSurvivesFailedNext`
covers retained context.

## Long-running streams

**Current contract.** The engine lexes a stream of unbounded length in
constant memory when token size, lookahead and retained input stay bounded
and the consumer keeps no tokens. After a warm-up, the live heap stays flat,
the goroutine count stays fixed, and allocations per token stay within a
measured budget. This holds for one scanner with rules from the three text
tiers (`rules/core`, `rules/base` and `rules/special`), for a mode driver
(several scanners over one cursor, with `Release` on every switch), and for
a byte stream read through `bytesource` with payloads read from the cursor
by their length. The cursor retains exactly the input of the tokens in the
context window: `Context` reaches back to the start of the oldest of them and no
further, and a token before the window is no longer readable. `Release` drops
the retained input to none. An open token holds memory in proportion to its
length, including lookahead. See
[memory held by an open token](#memory-held-by-an-open-token).

**Evidence.** `TestSoakMixedTiers`, `TestSoakModeDriver` and
`TestSoakByteStream` (`tests/soak_test.go`) lex 256 KiB of generated input per
workload, or 64 KiB under the race detector, and sample after a forced garbage
collection. They fail when the live heap rises along the stream (a
least-squares slope above 1/64 byte of heap per byte of input and more than
64 KiB of growth), when the live heap is more than 1 MiB above the baseline,
when the goroutine count changes, when the allocations per token pass the
budget recorded in the test, when the cursor retains more than the window, or
when input is still retained after `Release`. The slope and the allocations
are asserted only without the race detector. `TestSoakLeakVariants` proves
that each check fails with a deliberate leak. A long run is
`go test -timeout 0 -run Soak ./tests -soak=30m` (a duration or an input size
per workload).

**Current contract — `streamtest`.** The public package `streamtest` checks the
live-heap part of this contract for a user's own scanner, filter or mode driver:
it lexes a generated stream of a byte budget, samples the live heap after a
forced garbage collection, and fails past a ceiling (see its package
documentation). The stream examples under
[streams](https://github.com/xiam/bytescan-examples/tree/main/streams) in bytescan-examples use it.
The soak tests above keep their own generator and checks. **Evidence.**
`TestRunLong`, `TestLeakFails` and `TestLeakReleased`
(`streamtest/streamtest_test.go`); `Example` (`streamtest/example_test.go`).

## Concurrency boundaries

**Current contract.**

- `Next` is **safe for concurrent use** by multiple goroutines. Concurrent
  callers observe a single, deterministic, complete token stream; no token is
  duplicated or lost.
- `AddRule` is **not** safe for concurrent use with `Next`. All rules should be
  added **before** tokenization begins. (The engine guards the rule table with a
  lock and rebuilds its processor when a rule is added, so a concurrent
  `AddRule`+`Next` does not race in memory, but the *policy* is: register first,
  then tokenize. The committed concurrency tests exercise `Next`-only
  concurrency as the supported pattern.)
- A scanner created over a **shared cursor** (via `NewWithCursor`) should call
  `Release` before handing the cursor to another consumer. While the scanner holds
  its context-window checkpoints, a finite-retention cursor keeps that input
  reserved, and the other consumer hits `ErrRetentionExceeded` sooner than
  expected. After `Release`, `Context` returns `ErrPositionOutOfBuffer` until the
  next token commits. `Release` does not close the underlying reader and the
  scanner remains usable. A mode driver does this on every switch; see
  [Lexical modes](layers.md#lexical-modes-modes).

**Evidence.** `TestScannerConcurrentAccess` (4 goroutines, 5000 tokens, exact
count, no error); `TestScannerConcurrentDeterminism` (concurrent `Next` yields a
deterministic stream); `TestPanickingRuleConcurrentDeterminism` (the same
with a rule that panics in every identifier token);
`TestScannerConcurrentAddRuleAndNext` (concurrent `AddRule`+`Next` is
memory-race-clean, run under `-race`);
`TestScannerReleaseHandsOffSharedCursor` (after `Release`, another consumer reads
the remainder through the same finite-retention cursor).
