package envfs

import (
	"errors"
	"strings"
	"testing"
)

func block(t *testing.T, key, body, eol string) []byte {
	t.Helper()
	b, err := RenderBlock(key, []byte(body), eol)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseBlocksFindsSpans(t *testing.T) {
	a := "<!-- appraisal:item rule:FIX.md#a -->\n# Fixture A\nUse tabs.\n<!-- /appraisal:item -->\n"
	b := "<!-- appraisal:item rule:runtime/x.md -->\nNote.\n<!-- /appraisal:item -->\n"
	text := "# My notes\n\n" + a + "between\n" + b
	doc, err := ParseBlocks([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if doc.EOL != "\n" || !doc.FinalNewline || len(doc.Blocks) != 2 {
		t.Fatalf("doc=%+v", doc)
	}
	got := doc.Blocks[0]
	if got.Key != "rule:FIX.md#a" || text[got.Start:got.End] != a || text[got.BodyStart:got.BodyEnd] != "# Fixture A\nUse tabs.\n" {
		t.Fatalf("block a=%+v", got)
	}
	if doc.Blocks[1].Key != "rule:runtime/x.md" || text[doc.Blocks[1].Start:doc.Blocks[1].End] != b {
		t.Fatalf("block b=%+v", doc.Blocks[1])
	}
	if _, ok := doc.Find("rule:FIX.md#a"); !ok {
		t.Fatal("Find missed a")
	}
}

func TestParseBlocksRefusals(t *testing.T) {
	start := func(k string) string { return "<!-- appraisal:item " + k + " -->\n" }
	end := "<!-- /appraisal:item -->\n"
	cases := map[string]string{
		"duplicate key":        start("k") + "x\n" + end + start("k") + "y\n" + end,
		"unclosed":             "a\n" + start("k") + "x\n",
		"end without start":    "a\n" + end,
		"nested":               start("k") + start("j") + "x\n" + end + end,
		"trailing text":        "<!-- appraisal:item k --> extra\nx\n" + end,
		"leading text":         "x <!-- appraisal:item k -->\n" + end,
		"key with dashes":      start("a--b") + end,
		"key with gt":          start("a>b") + end,
		"empty key":            "<!-- appraisal:item  -->\n" + end,
		"mixed line endings":   "a\r\nb\n",
		"invalid utf-8":        "a\xff\n",
		"nul byte":             "a\x00\n",
		"bad end marker space": start("k") + "<!-- /appraisal:item  -->\n",
	}
	for name, text := range cases {
		if _, err := ParseBlocks([]byte(text)); !errors.Is(err, ErrBlockRefused) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestInsertRemoveRoundTripPreservesOutsideBytes(t *testing.T) {
	for _, original := range []string{"", "x", "x\n", "x\r\ny\r\n", "# Notes\n\nkeep\n"} {
		eol := "\n"
		if strings.Contains(original, "\r\n") {
			eol = "\r\n"
		}
		a, b := block(t, "rule:a", "# A\nalpha\n", eol), block(t, "rule:b", "# B\nbeta", eol)
		one, addedA, err := InsertBlock([]byte(original), a, "")
		if err != nil {
			t.Fatalf("%q insert a: %v", original, err)
		}
		if addedA != (original == "x") {
			t.Fatalf("%q addedEOL=%v", original, addedA)
		}
		two, addedB, err := InsertBlock(one, b, "rule:a")
		if err != nil || addedB {
			t.Fatalf("%q insert b: %v %v", original, err, addedB)
		}
		doc, err := ParseBlocks(two)
		if err != nil || len(doc.Blocks) != 2 || doc.Blocks[0].Key != "rule:b" || doc.Blocks[1].Key != "rule:a" {
			t.Fatalf("%q order: %+v %v", original, doc, err)
		}
		if eol == "\r\n" && strings.Count(string(two), "\r\n") != strings.Count(string(two), "\n") {
			t.Fatalf("%q: LF inside a CRLF file: %q", original, two)
		}
		back, err := RemoveBlock(two, "rule:b", addedB)
		if err != nil || string(back) != string(one) {
			t.Fatalf("%q remove b: %q %v", original, back, err)
		}
		back, err = RemoveBlock(back, "rule:a", addedA)
		if err != nil || string(back) != original {
			t.Fatalf("%q remove a: %q %v", original, back, err)
		}
	}
}

func TestInsertKeepsHandEditsBetweenBlocks(t *testing.T) {
	a, b, c := block(t, "a", "A\n", "\n"), block(t, "b", "B\n", "\n"), block(t, "c", "C\n", "\n")
	text := "top\n" + string(a) + "hand typed\n" + string(b) + "tail"
	out, added, err := InsertBlock([]byte(text), c, "b")
	if err != nil || added {
		t.Fatal(err, added)
	}
	if string(out) != "top\n"+string(a)+"hand typed\n"+string(c)+string(b)+"tail" {
		t.Fatalf("out=%q", out)
	}
	back, err := RemoveBlock(out, "c", false)
	if err != nil || string(back) != text {
		t.Fatalf("back=%q %v", back, err)
	}
}

func TestInsertBeforeMissingKeyRefused(t *testing.T) {
	if _, _, err := InsertBlock([]byte("x\n"), block(t, "a", "A\n", "\n"), "nope"); !errors.Is(err, ErrBlockMissing) {
		t.Fatalf("err=%v", err)
	}
}

func TestInsertDuplicateKeyRefused(t *testing.T) {
	a := block(t, "a", "A\n", "\n")
	if _, _, err := InsertBlock(a, a, ""); !errors.Is(err, ErrBlockRefused) {
		t.Fatalf("err=%v", err)
	}
}

func TestReplaceBlockOnlyTouchesItsSpan(t *testing.T) {
	a, b := block(t, "a", "A\n", "\n"), block(t, "b", "B\n", "\n")
	text := "x\n" + string(a) + "y\n" + string(b) + "z"
	a2 := block(t, "a", "A2\nmore\n", "\n")
	out, err := ReplaceBlock([]byte(text), "a", a2)
	if err != nil || string(out) != "x\n"+string(a2)+"y\n"+string(b)+"z" {
		t.Fatalf("out=%q %v", out, err)
	}
	if _, err := ReplaceBlock([]byte(text), "missing", a2); !errors.Is(err, ErrBlockMissing) {
		t.Fatalf("missing err=%v", err)
	}
	if _, err := ReplaceBlock([]byte(text), "a", block(t, "b", "B\n", "\n")); !errors.Is(err, ErrBlockRefused) {
		t.Fatalf("key change err=%v", err)
	}
}

func TestRenderBlock(t *testing.T) {
	if got := string(block(t, "k", "# T\nx", "\n")); got != "<!-- appraisal:item k -->\n# T\nx\n<!-- /appraisal:item -->\n" {
		t.Fatalf("got=%q", got)
	}
	if got := string(block(t, "k", "a\nb\n", "\r\n")); got != "<!-- appraisal:item k -->\r\na\r\nb\r\n<!-- /appraisal:item -->\r\n" {
		t.Fatalf("crlf=%q", got)
	}
	if got := string(block(t, "k", "a\r\nb\r\n", "\r\n")); got != "<!-- appraisal:item k -->\r\na\r\nb\r\n<!-- /appraisal:item -->\r\n" {
		t.Fatalf("crlf body kept=%q", got)
	}
	if _, err := RenderBlock("k", []byte("x\n<!-- /appraisal:item -->\n"), "\n"); !errors.Is(err, ErrBlockRefused) {
		t.Fatalf("marker in body err=%v", err)
	}
	if _, err := RenderBlock("a--b", []byte("x\n"), "\n"); !errors.Is(err, ErrBlockRefused) {
		t.Fatalf("bad key err=%v", err)
	}
	if body := BlockBody(block(t, "k", "a\nb\n", "\r\n")); string(body) != "a\nb\n" {
		t.Fatalf("BlockBody=%q", body)
	}
}

func TestWrapSpanMustSitOnLineBoundaries(t *testing.T) {
	text := "<!-- header -->\n\n# A\nalpha\n\n# B\nbeta\n"
	start := strings.Index(text, "# A")
	end := strings.Index(text, "# B")
	out, err := WrapSpan([]byte(text), start, end, "rule:a")
	if err != nil {
		t.Fatal(err)
	}
	want := "<!-- header -->\n\n<!-- appraisal:item rule:a -->\n# A\nalpha\n\n<!-- /appraisal:item -->\n# B\nbeta\n"
	if string(out) != want {
		t.Fatalf("out=%q", out)
	}
	if _, err := WrapSpan([]byte(text), start+1, end, "x"); !errors.Is(err, ErrBlockRefused) {
		t.Fatalf("mid-line start err=%v", err)
	}
	if _, err := WrapSpan([]byte(text), start, end-2, "x"); !errors.Is(err, ErrBlockRefused) {
		t.Fatalf("mid-line end err=%v", err)
	}
	if _, err := WrapSpan([]byte("a\nb"), 2, 3, "x"); !errors.Is(err, ErrBlockRefused) {
		t.Fatalf("no final EOL err=%v", err)
	}
	inner := strings.Index(string(out), "alpha")
	if _, err := WrapSpan(out, inner, inner+6, "x"); !errors.Is(err, ErrBlockRefused) {
		t.Fatalf("overlap err=%v", err)
	}
}
