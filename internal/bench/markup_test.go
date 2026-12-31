package bench

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/internal/counters"
	"github.com/xiam/bytescan/streamtest"
)

// TestMarkupInputPinned checks that the input of the case markup is the
// output of markupRecord from seed 188, with its pinned size and SHA-256.
func TestMarkupInputPinned(t *testing.T) {
	doc, err := io.ReadAll(streamtest.NewGenerator(188, markupRecord, streamtest.WithBudget(markupBudget)))
	require.NoError(t, err)
	require.Equal(t, 1048661, len(doc), "markup text size")

	const wantDigest = "a39d21dbc8dabda776c0b6b1b49e3390d482c6f9cf555b27ef6b7d071b64ff4b"
	sum := sha256.Sum256(doc)
	require.Equal(t, wantDigest, hex.EncodeToString(sum[:]), "markup text SHA-256")

	c, ok := findCase("markup")
	require.True(t, ok, `findCase("markup") finds nothing`)
	assert.True(t, bytes.Equal(input(t, c), doc), "the input of markup is not the generated text")
}

// TestMarkupCase lexes the case markup in each lane of the build. Every lane
// reads the same tokens, no token is unknown, the wrappers count every byte
// (lex checks that), and the instrumented lane sums the counters of the three
// scanners to the tokens that the harness read. The tokens are short: at
// most 2 bytes on average.
func TestMarkupCase(t *testing.T) {
	c, _ := findCase("markup")
	in := input(t, c)
	lanes := []Lane{Control, Wrapped}
	if tagged() {
		lanes = []Lane{Instrumented}
	}
	var tokens uint64
	for _, l := range lanes {
		res, err := lex(c, l, in, nop, nop)
		require.NoErrorf(t, err, "%s: %v", l, err)
		require.Falsef(t, res.Tokens == 0 || tokens != 0 && res.Tokens != tokens, "%s: %d tokens, want %d", l, res.Tokens, tokens)
		tokens = res.Tokens
		if l == Instrumented {
			assert.Falsef(t, res.Scanner.Tokens != res.Tokens || res.Scanner.Unknown != 0 || res.Cursor.FillBytes != uint64(len(in)),
				"the counters %+v and %+v do not match %d tokens of %d bytes", res.Scanner, res.Cursor, res.Tokens, len(in))
		}
	}
	assert.Falsef(t, float64(len(in))/float64(tokens) > 2, "%d bytes in %d tokens, want at most 2 bytes per token", len(in), tokens)
	t.Logf("%d bytes, %d tokens, %.2f bytes per token", len(in), tokens, float64(len(in))/float64(tokens))
}

// TestMarkupSwitches checks that the driver of markup reads tokens of each
// of its three scanners on the input of the case: the tag and the value
// scanners run, not only the inline one.
func TestMarkupSwitches(t *testing.T) {
	c, _ := findCase("markup")
	src, scanners := markupDriver(bytesource.NewCursor(bytes.NewReader(input(t, c))))
	require.Len(t, scanners, 3)
	seen := map[bytescan.TokenType]bool{}
	for {
		tok, err := src.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		seen[tok.Type()] = true
	}
	for _, typ := range []bytescan.TokenType{mTag, mName, mEq, mGT, mSlashGT, mDQ, mSQ, mUnq, mLinkMid, mImage, mEscape, mComment} {
		assert.Truef(t, seen[typ], "no token of type %s", typ)
	}
}

// TestAddScanner checks that addScanner sums every counter of
// counters.Scanner and keeps the larger MaxLive, so a counter added later
// is not dropped from the sum of a case with several scanners.
func TestAddScanner(t *testing.T) {
	var one counters.Scanner
	fill(reflect.ValueOf(&one).Elem())
	got := reflect.ValueOf(addScanner(one, one))
	var check func(v reflect.Value, path string)
	check = func(v reflect.Value, path string) {
		switch v.Kind() {
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				check(v.Field(i), path+"."+v.Type().Field(i).Name)
			}
		case reflect.Uint64:
			want := uint64(2)
			if path == ".MaxLive" {
				want = 1
			}
			assert.Equalf(t, want, v.Uint(), "addScanner: %s", path)
		default:
			assert.Failf(t, "unexpected counter kind", "%s is a %s; addScanner needs a rule for it", path, v.Kind())
		}
	}
	check(got, "")
}

// fill sets every uint64 under v to 1.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fill(v.Field(i))
		}
	case reflect.Uint64:
		v.SetUint(1)
	}
}
