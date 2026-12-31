package tests

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/rules/core"
)

func TestMultilingualSourceSlices(t *testing.T) {
	type tokenSlice struct {
		kind  bytescan.TokenType
		text  string
		bytes [2]int
		runes [2]int
	}
	fixtures := []struct {
		name  string
		input string
		want  []tokenSlice
	}{
		{"english", "color=blue", []tokenSlice{
			{"KEY", "color", [2]int{0, 5}, [2]int{0, 5}},
			{"EQUALS", "=", [2]int{5, 6}, [2]int{5, 6}},
			{"VALUE", "blue", [2]int{6, 10}, [2]int{6, 10}},
		}},
		{"arabic", "لون=أزرق", []tokenSlice{
			{"KEY", "لون", [2]int{0, 6}, [2]int{0, 3}},
			{"EQUALS", "=", [2]int{6, 7}, [2]int{3, 4}},
			{"VALUE", "أزرق", [2]int{7, 15}, [2]int{4, 8}},
		}},
		{"japanese", "色=青", []tokenSlice{
			{"KEY", "色", [2]int{0, 3}, [2]int{0, 1}},
			{"EQUALS", "=", [2]int{3, 4}, [2]int{1, 2}},
			{"VALUE", "青", [2]int{4, 7}, [2]int{2, 3}},
		}},
		{"composed", "café", []tokenSlice{
			{"WORD", "café", [2]int{0, 5}, [2]int{0, 4}},
		}},
		{"decomposed", "cafe\u0301", []tokenSlice{
			{"WORD", "cafe\u0301", [2]int{0, 6}, [2]int{0, 5}},
		}},
	}
	readers := []struct {
		name string
		open func(string) io.Reader
	}{
		{"whole", func(input string) io.Reader { return strings.NewReader(input) }},
		{"single-byte", func(input string) io.Reader { return iotest.OneByteReader(strings.NewReader(input)) }},
	}

	for _, fixture := range fixtures {
		for _, reader := range readers {
			t.Run(fixture.name+"/"+reader.name, func(t *testing.T) {
				scanner := bytescan.NewWithCursor(cursor.NewReader(reader.open(fixture.input)))
				// These rules match only the fixture literals.
				scanner.MustAddRule("KEY", core.AnyLiteral("color", "لون", "色"))
				scanner.MustAddRule("EQUALS", core.Literal("="))
				scanner.MustAddRule("VALUE", core.AnyLiteral("blue", "أزرق", "青"))
				scanner.MustAddRule("WORD", core.AnyLiteral("café", "cafe\u0301"))

				// Compare each reader with the same byte and rune oracle through EOF.
				for i, want := range fixture.want {
					token, err := scanner.Next()
					require.NoError(t, err, "token %d", i)
					require.NotNil(t, token, "token %d", i)
					start, end := token.Span().Start(), token.Span().End()
					got := tokenSlice{
						kind:  token.Type(),
						text:  token.Text(),
						bytes: [2]int{start.ByteOffset(), end.ByteOffset()},
						runes: [2]int{start.RuneOffset(), end.RuneOffset()},
					}
					require.Equal(t, want, got, "token %d", i)
					require.Equal(t, want.text, fixture.input[got.bytes[0]:got.bytes[1]], "source slice for token %d", i)
				}
				token, err := scanner.Next()
				require.ErrorIs(t, err, io.EOF)
				require.Nil(t, token)
			})
		}
	}
}
