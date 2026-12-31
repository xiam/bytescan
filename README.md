# bytescan

bytescan reads a stream of text or bytes and tells you what each piece is.
You describe the pieces with rules: a keyword, a word, a number, a frame
marker, a file signature. bytescan hands back each piece with its label and
its exact place in the input. It does not parse: what the pieces mean is up
to you.

One engine reads source code, prose in any script, logs, terminal output,
file formats and network protocols. Memory can stay bounded on a stream of
any length when token size, read-ahead and retained input stay bounded. By
default, a token still in progress can grow without a limit. Use
[`WithMaxTokenBytes`](docs/specs/resources-and-streams.md#speculative-lookahead-limits)
to bound the bytes scanned for one token, including read-ahead.

You get each piece while the input is still arriving, without waiting for the
end of it. `Next` returns a piece once the rules can see where it ends, which
is often one symbol after it. If a longer match is still possible, a
[pause in the input](docs/specs/resources-and-streams.md#partial-input-and-commitment)
can make `Next` return `ErrMoreInput` even when a shorter rule has matched.

When [sharing a cursor](docs/specs/resources-and-streams.md#a-scanner-over-a-shared-cursor),
allow room for earlier input that other readers still need.
`cursor.WithMaxRetained` bounds the bytes from the oldest active checkpoint
to the current logical cursor position.
`WithMaxTokenBytes` applies to one token attempt.

## Install

Use Go 1.21.1 or later. In your Go module, run:

```sh
go get github.com/xiam/bytescan
```

## Example: text

Find the keyword and the words in two lines of text, and where each one is.

```go
package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/rules/base"
	"github.com/xiam/bytescan/rules/core"
)

func main() {
	lx := bytescan.New(strings.NewReader("say hello\nto the world"))

	// "say" is both a keyword and a word: the rule added first wins.
	lx.MustAddRule("KEYWORD", core.Keyword("say", core.UnicodeLetter))
	lx.MustAddRule("WORD", base.Word())
	lx.MustAddRule("WHITESPACE", base.Whitespace())
	lx.MustAddRule("NEWLINE", base.Newline())

	for {
		tok, err := lx.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		if tok.Type() == "KEYWORD" || tok.Type() == "WORD" {
			fmt.Printf("line %d, column %d: %s %q\n",
				tok.Line(), tok.Column(), tok.Type(), tok.Text())
		}
	}
}
```

Output:

```text
line 1, column 0: KEYWORD "say"
line 1, column 4: WORD "hello"
line 2, column 0: WORD "to"
line 2, column 3: WORD "the"
line 2, column 7: WORD "world"
```

## Example: binary

The same scanner can read raw bytes. In a [SLIP frame](https://www.rfc-editor.org/rfc/rfc1055),
`C0` ends a packet. The pair `DB DC` carries that same value inside a packet.

For the input `01 02 DB DC 03 C0`, the scanner labels four pieces.
Each line shows the byte offset, label, length and original bytes.

```text
0 DATA 2 01 02
2 ESC_END 2 db dc
4 DATA 1 03
5 END 1 c0
```

[Run the complete binary example](docs/guides/escape-framed.md#run-the-scanner)
to see how the rules distinguish the two cases.

## What you can build

- [Find words across writing systems](https://github.com/xiam/bytescan-examples/tree/main/words).
  Rules can identify patterns in written text. Deciding where a word ends
  can also require context that the rules do not capture.
- [Read a live log](https://github.com/xiam/bytescan-examples/tree/main/streams/syslog)
  as messages arrive.
- [Scan JSON inside server-sent events](https://github.com/xiam/bytescan-examples/tree/main/streams/ssejson)
  by passing one scanner’s output to another.

Browse the [example catalogue](https://github.com/xiam/bytescan-examples)
for more languages, file formats and network protocols.

## Text that changes

When a user edits a line, `statelex` tells you which tokens changed and how
far the rest moved. See [Lexing text that changes](docs/guides/text-that-changes.md)
for an editor or an interactive prompt.

## Learn more

- [Choose a technique](docs/guides/README.md): start here to build a scanner
  for your own format.
- [The rules](docs/rules.md) and [how to write your own](docs/rule-authoring.md).
- [Long streams, bounds and memory](docs/guides/operations.md).
- [Packages at a glance](docs/README.md#packages-at-a-glance).
- [How the scanner works](docs/guides/how-it-works.md): positions, context and what
  each part does.
- [Generated code](docs/guides/generated-code.md): make a scanner of core rules faster with `go generate`, with the same tokens (experimental, package `exp/matcher`).
- [The specification](docs/specs/core-contract.md): the exact contract.
- [All documentation](docs/README.md).

## License

MIT License. See [LICENSE.md](LICENSE.md).
