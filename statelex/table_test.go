package statelex

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// editCase is one row of the edit cases of rule set A in
// docs/specs/resumable-lexing.md, in the notation of the document: ␣ is a
// space, ⏎ is a newline, a token is "TYPE text [start,end)", and — is no
// token.
type editCase struct {
	name     string
	before   string
	edit     string // "delete [a,b)", "insert X at k" or "replace [a,b) with X"
	restart  int
	removed  string
	inserted string
	sync     string // "new p = old q, TYPE", or "none"
}

// ruleSetACases holds every row of rule set A: A1 to A35, the ten backspaces
// and the one deletion. Rows are in the order of the document.
var ruleSetACases = []editCase{
	// Deleting.
	{
		name:     "A1 join two words",
		before:   "foo␣bar⏎",
		edit:     "delete [3,4)",
		restart:  0,
		removed:  "WORD foo [0,3), WS ␣ [3,4), WORD bar [4,7)",
		inserted: "WORD foobar [0,6)",
		sync:     "new 6 = old 7, NL",
	},
	{
		name:     "A2 join two operators",
		before:   "a␣=␣=␣b⏎",
		edit:     "delete [3,4)",
		restart:  2,
		removed:  "OP = [2,3), WS ␣ [3,4), OP = [4,5)",
		inserted: "OP == [2,4)",
		sync:     "new 4 = old 5, WS",
	},
	{
		name:     "A3 join a number",
		before:   "12␣.5⏎",
		edit:     "delete [2,3)",
		restart:  0,
		removed:  "NUMBER 12 [0,2), WS ␣ [2,3), OP . [3,4), NUMBER 5 [4,5)",
		inserted: "NUMBER 12.5 [0,4)",
		sync:     "new 4 = old 5, NL",
	},
	{
		name:     "A4 delete a word between spaces",
		before:   "one␣two␣three⏎",
		edit:     "delete [4,7)",
		restart:  3,
		removed:  "WS ␣ [3,4), WORD two [4,7), WS ␣ [7,8)",
		inserted: "WS ␣␣ [3,5)",
		sync:     "new 5 = old 8, WORD",
	},
	{
		name:     "A5 delete inside a token",
		before:   "hello␣world⏎",
		edit:     "delete [2,4)",
		restart:  0,
		removed:  "WORD hello [0,5)",
		inserted: "WORD heo [0,3)",
		sync:     "new 3 = old 5, WS",
	},
	{
		name:     "A6 delete a selection across tokens",
		before:   "a␣=␣b␣+␣c␣*␣d⏎",
		edit:     "delete [5,9)",
		restart:  4,
		removed:  "WS ␣ [5,6), OP + [6,7), WS ␣ [7,8), WORD c [8,9)",
		inserted: "—",
		sync:     "new 5 = old 9, WS",
	},
	{
		name:     "A7 delete a chunk at the beginning",
		before:   "x␣=␣1⏎y␣=␣2⏎z␣=␣3⏎",
		edit:     "delete [0,6)",
		restart:  0,
		removed:  "WORD x [0,1), WS ␣ [1,2), OP = [2,3), WS ␣ [3,4), NUMBER 1 [4,5), NL ⏎ [5,6)",
		inserted: "—",
		sync:     "new 1 = old 7, WS",
	},
	{
		name:     "A26 join two lines",
		before:   "a␣=␣1⏎b␣=␣2⏎",
		edit:     "delete [5,6)",
		restart:  4,
		removed:  "NL ⏎ [5,6)",
		inserted: "—",
		sync:     "new 6 = old 7, WS",
	},
	{
		name:     "A34 delete everything",
		before:   "x␣=␣1⏎",
		edit:     "delete [0,6)",
		restart:  0,
		removed:  "WORD x [0,1), WS ␣ [1,2), OP = [2,3), WS ␣ [3,4), NUMBER 1 [4,5), NL ⏎ [5,6)",
		inserted: "—",
		sync:     "none",
	},
	// Inserting.
	{
		name:     "A9 insert inside a word",
		before:   "ab␣cd⏎",
		edit:     "insert X at 1",
		restart:  0,
		removed:  "WORD ab [0,2)",
		inserted: "WORD aXb [0,3)",
		sync:     "new 3 = old 2, WS",
	},
	{
		name:     "A10 an insertion splits a token",
		before:   "foobar⏎",
		edit:     "insert ␣ at 3",
		restart:  0,
		removed:  "WORD foobar [0,6)",
		inserted: "WORD foo [0,3), WS ␣ [3,4), WORD bar [4,7)",
		sync:     "new 7 = old 6, NL",
	},
	{
		name:     "A11 insert new tokens between tokens",
		before:   "a␣b⏎",
		edit:     "insert +␣ at 2",
		restart:  1,
		removed:  "—",
		inserted: "OP + [2,3), WS ␣ [3,4)",
		sync:     "new 4 = old 2, WORD",
	},
	{
		name:     "A27 split a line",
		before:   "a␣=␣1␣b␣=␣2⏎",
		edit:     "replace [5,6) with ⏎",
		restart:  4,
		removed:  "WS ␣ [5,6)",
		inserted: "NL ⏎ [5,6)",
		sync:     "new 7 = old 7, WS",
	},
	{
		name:     "A29 insert a line at the beginning",
		before:   "b␣=␣2⏎",
		edit:     "insert a␣=␣1⏎ at 0",
		restart:  0,
		removed:  "—",
		inserted: "WORD a [0,1), WS ␣ [1,2), OP = [2,3), WS ␣ [3,4), NUMBER 1 [4,5), NL ⏎ [5,6)",
		sync:     "new 7 = old 1, WS",
	},
	{
		name:     "A30 append a line at the end",
		before:   "a␣=␣1⏎",
		edit:     "insert b␣=␣2⏎ at 6",
		restart:  6,
		removed:  "—",
		inserted: "WORD b [6,7), WS ␣ [7,8), OP = [8,9), WS ␣ [9,10), NUMBER 2 [10,11), NL ⏎ [11,12)",
		sync:     "none",
	},
	{
		name:     "A35 load a text into an empty lexer",
		before:   "",
		edit:     "insert x␣=␣1⏎ at 0",
		restart:  0,
		removed:  "—",
		inserted: "WORD x [0,1), WS ␣ [1,2), OP = [2,3), WS ␣ [3,4), NUMBER 1 [4,5), NL ⏎ [5,6)",
		sync:     "none",
	},
	// Replacing.
	{
		name:     "A8 select all, then paste",
		before:   "x␣=␣1⏎y␣=␣2⏎",
		edit:     "replace [0,12) with say␣\"hi\"⏎",
		restart:  0,
		removed:  "WORD x [0,1), WS ␣ [1,2), OP = [2,3), WS ␣ [3,4), NUMBER 1 [4,5), NL ⏎ [5,6), WORD y [6,7), WS ␣ [7,8), OP = [8,9), WS ␣ [9,10), NUMBER 2 [10,11)",
		inserted: "WORD say [0,3), WS ␣ [3,4), STRING \"hi\" [4,8)",
		sync:     "none",
	},
	{
		name:     "A12 a token that read far ahead",
		before:   "12.x⏎",
		edit:     "replace [3,4) with 5",
		restart:  0,
		removed:  "NUMBER 12 [0,2), OP . [2,3), WORD x [3,4)",
		inserted: "NUMBER 12.5 [0,4)",
		sync:     "new 4 = old 4, NL",
	},
	{
		name:     "A13 replace a selection",
		before:   "a␣=␣b␣+␣c⏎",
		edit:     "replace [4,9) with 12",
		restart:  3,
		removed:  "WORD b [4,5), WS ␣ [5,6), OP + [6,7), WS ␣ [7,8), WORD c [8,9)",
		inserted: "NUMBER 12 [4,6)",
		sync:     "new 6 = old 9, NL",
	},
	{
		name:     "A24 replace a word with itself",
		before:   "foo␣bar⏎",
		edit:     "replace [4,7) with bar",
		restart:  3,
		removed:  "—",
		inserted: "—",
		sync:     "new 7 = old 7, NL",
	},
	{
		name:     "A25 same shape, new bytes",
		before:   "foo␣bar⏎",
		edit:     "replace [4,7) with baz",
		restart:  3,
		removed:  "WORD bar [4,7)",
		inserted: "WORD baz [4,7)",
		sync:     "new 7 = old 7, NL",
	},
	// Strings and comments.
	{
		name:     "A14 type an opening quote",
		before:   "x␣=␣hi␣there⏎",
		edit:     "insert \" at 4",
		restart:  3,
		removed:  "—",
		inserted: "UNKNOWN \" [4,5)",
		sync:     "new 5 = old 4, WORD",
	},
	{
		name:     "A15 type the closing quote",
		before:   "x␣=␣\"hi␣there⏎",
		edit:     "insert \" at 13",
		restart:  4,
		removed:  "UNKNOWN \" [4,5), WORD hi [5,7), WS ␣ [7,8), WORD there [8,13)",
		inserted: "STRING \"hi␣there\" [4,14)",
		sync:     "new 14 = old 13, NL",
	},
	{
		name:     "A16 delete the closing quote",
		before:   "x␣=␣\"hi␣there\"␣+␣y⏎",
		edit:     "delete [13,14)",
		restart:  4,
		removed:  "STRING \"hi␣there\" [4,14)",
		inserted: "UNKNOWN \" [4,5), WORD hi [5,7), WS ␣ [7,8), WORD there [8,13)",
		sync:     "new 13 = old 14, WS",
	},
	{
		name:     "A17 delete the opening quote",
		before:   "x␣=␣\"hi␣there\"␣+␣y⏎",
		edit:     "delete [4,5)",
		restart:  3,
		removed:  "STRING \"hi␣there\" [4,14)",
		inserted: "WORD hi [4,6), WS ␣ [6,7), WORD there [7,12), UNKNOWN \" [12,13)",
		sync:     "new 13 = old 14, WS",
	},
	{
		name:     "A18 delete the first of two comment ends",
		before:   "a␣/*␣x␣*/␣b␣/*␣y␣*/␣c⏎",
		edit:     "delete [7,9)",
		restart:  2,
		removed:  "COMMENT /*␣x␣*/ [2,9), WS ␣ [9,10), WORD b [10,11), WS ␣ [11,12), COMMENT /*␣y␣*/ [12,19)",
		inserted: "COMMENT /*␣x␣␣b␣/*␣y␣*/ [2,17)",
		sync:     "new 17 = old 19, WS",
	},
	{
		name:     "A19 delete the only comment end",
		before:   "a␣/*␣x␣*/␣b⏎c⏎",
		edit:     "delete [7,9)",
		restart:  2,
		removed:  "COMMENT /*␣x␣*/ [2,9), WS ␣ [9,10)",
		inserted: "OP / [2,3), OP * [3,4), WS ␣ [4,5), WORD x [5,6), WS ␣␣ [6,8)",
		sync:     "new 8 = old 10, WORD",
	},
	{
		name:     "A20 delete the comment start",
		before:   "a␣/*␣x␣*/␣b⏎",
		edit:     "delete [2,4)",
		restart:  1,
		removed:  "WS ␣ [1,2), COMMENT /*␣x␣*/ [2,9)",
		inserted: "WS ␣␣ [1,3), WORD x [3,4), WS ␣ [4,5), OP * [5,6), OP / [6,7)",
		sync:     "new 7 = old 9, WS",
	},
	{
		name:     "A21 type a comment start before an existing end",
		before:   "a␣x␣*/␣b⏎c⏎",
		edit:     "insert /*␣ at 2",
		restart:  1,
		removed:  "WORD x [2,3), WS ␣ [3,4), OP * [4,5), OP / [5,6)",
		inserted: "COMMENT /*␣x␣*/ [2,9)",
		sync:     "new 9 = old 6, WS",
	},
	{
		name:     "A22 type a comment start with no end",
		before:   "a␣x␣b⏎c⏎",
		edit:     "insert /*␣ at 2",
		restart:  1,
		removed:  "—",
		inserted: "OP / [2,3), OP * [3,4), WS ␣ [4,5)",
		sync:     "new 5 = old 2, WORD",
	},
	{
		name:     "A31 edit after an unclosed comment start",
		before:   "a␣/*␣x⏎b⏎",
		edit:     "insert z at 8",
		restart:  2,
		removed:  "WORD b [7,8)",
		inserted: "WORD bz [7,9)",
		sync:     "new 9 = old 8, NL",
	},
	{
		name:     "A32 close the comment at the end",
		before:   "a␣/*␣x⏎b⏎",
		edit:     "insert ␣*/ at 8",
		restart:  2,
		removed:  "OP / [2,3), OP * [3,4), WS ␣ [4,5), WORD x [5,6), NL ⏎ [6,7), WORD b [7,8)",
		inserted: "COMMENT /*␣x⏎b␣*/ [2,11)",
		sync:     "new 11 = old 8, NL",
	},
	// The end of the text.
	{
		name:     "A23 type at the end, no final newline",
		before:   "foo",
		edit:     "insert d at 3",
		restart:  0,
		removed:  "WORD foo [0,3)",
		inserted: "WORD food [0,4)",
		sync:     "none",
	},
	{
		name:     "A28 type before the final newline",
		before:   "x␣=␣fo⏎",
		edit:     "insert o at 6",
		restart:  4,
		removed:  "WORD fo [4,6)",
		inserted: "WORD foo [4,7)",
		sync:     "new 7 = old 6, NL",
	},
	{
		name:     "A33 close a string at the very end",
		before:   "x␣=␣\"ab",
		edit:     "insert \" at 7",
		restart:  4,
		removed:  "UNKNOWN \" [4,5), WORD ab [5,7)",
		inserted: "STRING \"ab\" [4,8)",
		sync:     "none",
	},
	// Ten backspaces.
	{
		name:     "backspace 1",
		before:   "total␣=␣alpha␣+␣beta⏎",
		edit:     "delete [12,13)",
		restart:  8,
		removed:  "WORD alpha [8,13)",
		inserted: "WORD alph [8,12)",
		sync:     "new 12 = old 13, WS",
	},
	{
		name:     "backspace 2",
		before:   "total␣=␣alph␣+␣beta⏎",
		edit:     "delete [11,12)",
		restart:  8,
		removed:  "WORD alph [8,12)",
		inserted: "WORD alp [8,11)",
		sync:     "new 11 = old 12, WS",
	},
	{
		name:     "backspace 3",
		before:   "total␣=␣alp␣+␣beta⏎",
		edit:     "delete [10,11)",
		restart:  8,
		removed:  "WORD alp [8,11)",
		inserted: "WORD al [8,10)",
		sync:     "new 10 = old 11, WS",
	},
	{
		name:     "backspace 4",
		before:   "total␣=␣al␣+␣beta⏎",
		edit:     "delete [9,10)",
		restart:  8,
		removed:  "WORD al [8,10)",
		inserted: "WORD a [8,9)",
		sync:     "new 9 = old 10, WS",
	},
	{
		name:     "backspace 5",
		before:   "total␣=␣a␣+␣beta⏎",
		edit:     "delete [8,9)",
		restart:  7,
		removed:  "WS ␣ [7,8), WORD a [8,9), WS ␣ [9,10)",
		inserted: "WS ␣␣ [7,9)",
		sync:     "new 9 = old 10, OP",
	},
	{
		name:     "backspace 6",
		before:   "total␣=␣␣+␣beta⏎",
		edit:     "delete [7,8)",
		restart:  6,
		removed:  "WS ␣␣ [7,9)",
		inserted: "WS ␣ [7,8)",
		sync:     "new 8 = old 9, OP",
	},
	{
		name:     "backspace 7",
		before:   "total␣=␣+␣beta⏎",
		edit:     "delete [6,7)",
		restart:  5,
		removed:  "WS ␣ [5,6), OP = [6,7), WS ␣ [7,8)",
		inserted: "WS ␣␣ [5,7)",
		sync:     "new 7 = old 8, OP",
	},
	{
		name:     "backspace 8",
		before:   "total␣␣+␣beta⏎",
		edit:     "delete [5,6)",
		restart:  0,
		removed:  "WS ␣␣ [5,7)",
		inserted: "WS ␣ [5,6)",
		sync:     "new 6 = old 7, OP",
	},
	{
		name:     "backspace 9",
		before:   "total␣+␣beta⏎",
		edit:     "delete [4,5)",
		restart:  0,
		removed:  "WORD total [0,5)",
		inserted: "WORD tota [0,4)",
		sync:     "new 4 = old 5, WS",
	},
	{
		name:     "backspace 10",
		before:   "tota␣+␣beta⏎",
		edit:     "delete [3,4)",
		restart:  0,
		removed:  "WORD tota [0,4)",
		inserted: "WORD tot [0,3)",
		sync:     "new 3 = old 4, WS",
	},
	{
		name:     "one deletion",
		before:   "total␣=␣alpha␣+␣beta⏎",
		edit:     "delete [3,13)",
		restart:  0,
		removed:  "WORD total [0,5), WS ␣ [5,6), OP = [6,7), WS ␣ [7,8), WORD alpha [8,13)",
		inserted: "WORD tot [0,3)",
		sync:     "new 3 = old 13, WS",
	},
}

// parseEdit reads an edit in the notation of the document.
func parseEdit(t *testing.T, s string) Edit {
	t.Helper()
	f := strings.Fields(s)
	rng := func(r string) (int, int) {
		a, b, ok := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(r, "["), ")"), ",")
		require.True(t, ok, s)
		x, err := strconv.Atoi(a)
		require.NoError(t, err)
		y, err := strconv.Atoi(b)
		require.NoError(t, err)
		return x, y
	}
	switch {
	case len(f) == 2 && f[0] == "delete":
		a, b := rng(f[1])
		return Delete(a, b)
	case len(f) == 4 && f[0] == "insert" && f[2] == "at":
		at, err := strconv.Atoi(f[3])
		require.NoError(t, err)
		return Insert(at, []byte(plain(f[1])))
	case len(f) == 4 && f[0] == "replace" && f[2] == "with":
		a, b := rng(f[1])
		return Edit{Start: a, End: b, Text: []byte(plain(f[3]))}
	}
	require.FailNowf(t, "unexpected test state", "bad edit %q", s)
	return Edit{}
}

// TestEditCasesRuleSetA applies the edit of every row of rule set A to a
// lexer that holds the text of the row, and checks the change, the restart
// point, the sync point and the tokens held after the edit.
func TestEditCasesRuleSetA(t *testing.T) {
	require.Len(t, ruleSetACases, 46) // A1 to A35, ten backspaces, one deletion
	for _, c := range ruleSetACases {
		t.Run(c.name, func(t *testing.T) {
			before := plain(c.before)
			lx := newLexer(t, ruleSetA(), before)
			e := parseEdit(t, c.edit)
			after := before[:e.Start] + string(e.Text) + before[e.End:]

			ch, err := lx.Apply(e)
			require.NoError(t, err)
			require.Equal(t, c.removed, tokenList(ch.Removed, before), "removed")
			require.Equal(t, c.inserted, tokenList(ch.Inserted, after), "inserted")
			require.Equal(t, scan(t, ruleSetA(), after), held(lx), "held tokens")
			require.Equal(t, after, heldText(lx))

			// The work of re-lexing: the run starts at the restart point of
			// the row and ends at its sync point.
			run := lx.lastRun
			require.Equal(t, c.restart, run.restart, "restart")
			sync := "none"
			if run.synced {
				typ := lx.toks.at(run.end).typ
				sync = fmt.Sprintf("new %d = old %d, %s", run.end, run.syncOld, typ)
			}
			require.Equal(t, c.sync, sync, "sync")
			if !run.synced {
				require.Equal(t, len(after), run.end)
			}
			if strings.HasPrefix(c.name, "backspace") {
				require.Less(t, run.end-run.restart, len(after), "the run is shorter than the text")
			}

			// Change.Start, OldEnd and NewEnd bound the tokens of the change.
			if len(ch.Removed) > 0 {
				require.Equal(t, ch.Removed[0].Start, ch.Start)
				require.Equal(t, ch.Removed[len(ch.Removed)-1].End, ch.OldEnd)
			} else {
				require.Equal(t, ch.Start, ch.OldEnd)
			}
			if len(ch.Inserted) > 0 {
				require.Equal(t, ch.Inserted[0].Start, ch.Start)
				require.Equal(t, ch.Inserted[len(ch.Inserted)-1].End, ch.NewEnd)
			} else {
				require.Equal(t, ch.Start, ch.NewEnd)
			}
			require.Equal(t, len(after)-len(before), ch.Shift())
		})
	}
}

// TestEmptyChangePlace checks where an empty change sits: where the trim at
// the start and the trim at the end meet. In case A24, "bar" replaced with
// "bar" in "foo bar\n", that place is offset 7 (owner decision,
// 2026-11-19).
func TestEmptyChangePlace(t *testing.T) {
	lx := newLexer(t, ruleSetA(), "foo bar\n")
	ch, err := lx.Apply(Edit{Start: 4, End: 7, Text: []byte("bar")})
	require.NoError(t, err)
	require.Equal(t, Change{Start: 7, OldEnd: 7, NewEnd: 7}, ch)
	require.Equal(t, 0, ch.Shift())
}

// TestTenBackspacesInARow applies the ten backspaces to one lexer, one after
// the other, and checks that each change is the change of its row.
func TestTenBackspacesInARow(t *testing.T) {
	var rows []editCase
	for _, c := range ruleSetACases {
		if strings.HasPrefix(c.name, "backspace") {
			rows = append(rows, c)
		}
	}
	require.Len(t, rows, 10)
	lx := newLexer(t, ruleSetA(), plain(rows[0].before))
	for _, c := range rows {
		before := heldText(lx)
		require.Equal(t, plain(c.before), before, c.name)
		e := parseEdit(t, c.edit)
		ch, err := lx.Apply(e)
		require.NoError(t, err)
		after := heldText(lx)
		require.Equal(t, c.removed, tokenList(ch.Removed, before), c.name)
		require.Equal(t, c.inserted, tokenList(ch.Inserted, after), c.name)
	}
	require.Equal(t, "tot␣+␣beta⏎", visible(heldText(lx)))
}
