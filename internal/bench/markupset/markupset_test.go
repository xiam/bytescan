package markupset

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
)

// The case coldempty of the harness of internal/bench (cold.go): the cold
// build of the three scanners of markup in a program that registers no
// generated matcher. This test binary is that program: it does not link
// internal/bench, whose generated matchers register when it starts.
//
// The runner internal/bench/cmd/benchreport runs BenchmarkCase of this binary
// with -test.benchtime 1x and -lane control, one run per process, as it runs
// the cases of internal/bench, and reads its output the same way.

// laneFlag is the flag -lane of the binary of internal/bench. This binary has
// only the control lane: no counter and no meter.
var laneFlag = flag.String("lane", "control", "the lane of BenchmarkCase: only control")

// TestMain prints the lane as a configuration line ("lane: control"), as the
// binary of internal/bench does.
func TestMain(m *testing.M) {
	flag.Parse()
	if *laneFlag != "control" {
		fmt.Fprintf(os.Stderr, "markupset: the lane %q: only control\n", *laneFlag)
		os.Exit(2)
	}
	fmt.Println("lane: control")
	os.Exit(m.Run())
}

// sink keeps the last token, so that the compiler keeps the loop.
var sink *bytescan.Token

// lexCold builds the three scanners anew on a byte cursor over in, and lexes
// in to its end. It calls start before the first Next and stop after the last
// one, so that the build of the rules and of the scanners is outside the
// interval, and the choice of their path, at the first token, is inside. It
// returns the number of tokens.
func lexCold(in []byte, start, stop func()) (int, error) {
	inline, tag, value := Scanners()
	src, _ := Driver(bytesource.NewCursor(bytes.NewReader(in)), inline, tag, value)

	tokens := 0
	var err error
	start()
	for {
		var tok *bytescan.Token
		if tok, err = src.Next(); err != nil {
			break
		}
		if tok.Type() == bytescan.TokenTypeUnknown {
			err = fmt.Errorf("markupset: an unknown token at byte %d", tok.Offset())
			break
		}
		tokens++
		sink = tok
	}
	stop()
	if err != io.EOF {
		return 0, err
	}
	return tokens, nil
}

// BenchmarkCase runs the case coldempty: BenchmarkCase/coldempty, with the
// interval of lexCold.
func BenchmarkCase(b *testing.B) {
	b.Run("coldempty", func(b *testing.B) {
		in := ColdInput()
		b.ReportAllocs()
		b.StopTimer()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := lexCold(in, b.StartTimer, b.StopTimer); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// TestColdEmpty lexes the input of coldempty: 64 bytes, and every token is
// known.
func TestColdEmpty(t *testing.T) {
	in := ColdInput()
	if len(in) != 64 {
		t.Fatalf("the input has %d bytes, want 64", len(in))
	}
	tokens, err := lexCold(in, func() {}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if tokens == 0 {
		t.Fatal("no token")
	}
}
