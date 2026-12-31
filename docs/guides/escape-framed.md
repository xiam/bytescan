# Guide: escape-framed bytes

SLIP (RFC 1055) frames packets on a serial line with a delimiter byte, and
escapes the delimiter inside the data with a two-byte pair. Every token is
decided by its bytes, so one scanner with four rules lexes it: no driver, no
mode and no length.

## Rules

Read the bytes through `bytesource.NewCursor` and match them with the rules
of `rules/octet` and `rules/core`:

- **The delimiter:** `octet.Set(0xC0)`.
- **The data:** `core.RuneRunMax(dataByte, n)`, a bounded run of every byte
  except the delimiter and the escape byte. Build the class from
  `bytesource.AnyByte`.
- **Each escape pair:** one `octet.Literal`, with its own type: `DB DC`
  stands for a data byte C0, and `DB DD` for a data byte DB.

## Registration order

No order is needed. The rules start with different bytes, except the two
escape pairs, which differ in their second byte.

## Run the scanner

This program reads two frames. Look for the two different escape pairs in
the output. Each occupies two bytes in the input.

```go
package main

import (
	"bytes"
	"fmt"
	"io"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/rules/core"
	"github.com/xiam/bytescan/rules/octet"
)

func main() {
	frames := []byte{0x01, 0x02, 0xDB, 0xDC, 0x03, 0xC0, 0xDB, 0xDD, 0xFF, 0xC0}

	// bytesource lets the scanner read bytes: each byte is one symbol.
	lx := bytescan.NewWithCursor(bytesource.NewCursor(bytes.NewReader(frames)))

	// DATA is any byte but C0 and DB, at most 1000 bytes in one token.
	data := bytesource.AnyByte.And(core.RuneSet(bytesource.Text("\xC0\xDB")).Not())
	lx.MustAddRule("END", octet.Set(0xC0))
	lx.MustAddRule("DATA", core.RuneRunMax(data, 1000))
	lx.MustAddRule("ESC_END", octet.Literal([]byte{0xDB, 0xDC}))
	lx.MustAddRule("ESC_ESC", octet.Literal([]byte{0xDB, 0xDD}))

	for {
		tok, err := lx.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		fmt.Println(bytesource.Hex(tok))
	}
}
```

Output (byte offset, type, length, bytes):

```text
0 DATA 2 01 02
2 ESC_END 2 db dc
4 DATA 1 03
5 END 1 c0
6 ESC_ESC 2 db dd
8 DATA 1 ff
9 END 1 c0
```

The same program runs as `Example_binary` in
[`example_readme_test.go`](../../example_readme_test.go).
Return to the [binary example](../../README.md#example-binary).

## Traps

- **Use `bytesource.Text` for bytes of 0x80 or above.** A Go string such as
  `"\xC0"` is not valid UTF-8: `core.RuneSet("\xC0")` decodes it to U+FFFD and
  never matches the byte. Write `core.RuneSet(bytesource.Text("\xC0\xDB"))`,
  or use the rules of `rules/octet`, which take bytes.
- **Bound the data run.** A stream that has lost its delimiters would grow one
  `DATA` token without bound. With `RuneRunMax` it comes out in pieces.
- **Leave a lone escape byte as `UNKNOWN`.** An ESC followed by any other byte
  matches no rule: the ESC is `UNKNOWN`, and the byte after it is lexed on its
  own, so a delimiter after a lone ESC still ends the frame.
- **Do not unescape in the scanner.** The consumer turns `ESC_END` into C0 and
  `ESC_ESC` into DB when it rebuilds the packet.
- **The guard counts bytes.** On a `bytesource.NewCursor` cursor every byte,
  0x80 or above too, counts one, so set the guard a little above the largest
  token in bytes ([operations.md](operations.md)).

## Tests to write

- A golden test in hex with frames that hold each escape pair, empty frames,
  a lone escape byte, and an escape byte at the end of the input.
- A long-run test with `streamtest.Run` and a test of a stream with no
  delimiter: bounded `DATA` pieces and no error.

## Examples

[slip](https://github.com/xiam/bytescan-examples/tree/main/streams/slip): a delimiter byte and byte
stuffing, with byte rules.
