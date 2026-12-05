package envfs

import (
	"errors"
	"slices"
	"testing"
)

func TestParseIndexLinks(t *testing.T) {
	body := "# Index\n" +
		"- [Deploy notes](deploy-notes.md) — how deploys run\n" +
		"* [Style](./testing-style.md)\n" +
		"Plain prose about this project.\n" +
		"- [Nested](sub/b.md)\n" +
		"- [Web](https://example.invalid/c.md)\n" +
		"- [One](a.md) and [two](b.md)\n"
	lines, err := ParseIndex([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{nil, {"deploy-notes.md"}, {"testing-style.md"}, nil, nil, nil, {"a.md", "b.md"}}
	if len(lines) != len(want) {
		t.Fatalf("%d lines", len(lines))
	}
	for i, l := range lines {
		if !slices.Equal(l.Links, want[i]) {
			t.Fatalf("line %d links %q, want %q", i, l.Links, want[i])
		}
		if l.N != i {
			t.Fatalf("line %d numbered %d", i, l.N)
		}
	}
	if got := IndexLinksTo(lines, "b.md"); len(got) != 1 || got[0].N != 6 {
		t.Fatalf("links to b.md %+v", got)
	}
}

func TestInsertAfterAnchorAndAtEnd(t *testing.T) {
	for _, tc := range []struct{ name, body, after, want string }{
		{"after anchor", "a\nb\nc\n", "b", "a\nb\nNEW [x](x.md)\nc\n"},
		{"anchor absent", "a\nb\n", "z", "a\nb\nNEW [x](x.md)\n"},
		{"anchor twice", "b\nb\n", "b", "b\nb\nNEW [x](x.md)\n"},
		{"empty file", "", "", "NEW [x](x.md)\n"},
		{"anchor is last line", "a\nb\n", "b", "a\nb\nNEW [x](x.md)\n"},
	} {
		out, _, err := InsertIndexLine([]byte(tc.body), "NEW [x](x.md)", tc.after)
		if err != nil || string(out) != tc.want {
			t.Fatalf("%s: %q %v, want %q", tc.name, out, err, tc.want)
		}
	}
	if _, _, err := InsertIndexLine([]byte("- [x](x.md)\n"), "- [X](x.md) again", ""); !errors.Is(err, ErrIndexRefused) {
		t.Fatalf("second line for one file: %v", err)
	}
	if _, _, err := InsertIndexLine([]byte(""), "two\nlines", ""); !errors.Is(err, ErrIndexRefused) {
		t.Fatalf("line with a newline: %v", err)
	}
}

func TestInsertKeepsFinalNewlineState(t *testing.T) {
	for _, tc := range []struct{ body, after, want string }{
		{"a\nb", "", "a\nb\nc"},
		{"a\nb\n", "", "a\nb\nc\n"},
		{"a\nb", "b", "a\nb\nc"},
		{"a\nb", "a", "a\nc\nb"},
	} {
		out, _, err := InsertIndexLine([]byte(tc.body), "c", tc.after)
		if err != nil || string(out) != tc.want {
			t.Fatalf("%q after %q: %q %v, want %q", tc.body, tc.after, out, err, tc.want)
		}
	}
}

func TestCRLFIndexStaysCRLF(t *testing.T) {
	body := "a\r\n- [x](x.md)\r\n"
	out, _, err := InsertIndexLine([]byte(body), "- [y](y.md)", "a")
	if err != nil || string(out) != "a\r\n- [y](y.md)\r\n- [x](x.md)\r\n" {
		t.Fatalf("insert %q %v", out, err)
	}
	back, removed, err := RemoveIndexLine(out, "y.md", "- [y](y.md)")
	if err != nil || string(back) != body || removed != "- [y](y.md)" {
		t.Fatalf("remove %q %q %v", back, removed, err)
	}
}

func TestMixedLineEndingsRefused(t *testing.T) {
	if _, err := ParseIndex([]byte("a\r\nb\n")); !errors.Is(err, ErrIndexRefused) {
		t.Fatalf("mixed endings: %v", err)
	}
}

func TestRemoveExactAndReworded(t *testing.T) {
	body := "# Index\n- [X](x.md) — recorded\nhand line\n"
	out, removed, err := RemoveIndexLine([]byte(body), "x.md", "- [X](x.md) — recorded")
	if err != nil || string(out) != "# Index\nhand line\n" || removed != "- [X](x.md) — recorded" {
		t.Fatalf("exact %q %q %v", out, removed, err)
	}
	if _, _, err := RemoveIndexLine([]byte(body), "x.md", "- [X](x.md) — other"); !errors.Is(err, ErrIndexRefused) {
		t.Fatalf("reworded with want: %v", err)
	}
	out, removed, err = RemoveIndexLine([]byte(body), "x.md", "")
	if err != nil || string(out) != "# Index\nhand line\n" || removed != "- [X](x.md) — recorded" {
		t.Fatalf("any text %q %q %v", out, removed, err)
	}
}

func TestRemoveLastLineWithoutFinalNewline(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"a\n- [b](b.md)", "a"},
		{"- [b](b.md)", ""},
		{"- [b](b.md)\n", ""},
	} {
		out, _, err := RemoveIndexLine([]byte(tc.body), "b.md", "")
		if err != nil || string(out) != tc.want {
			t.Fatalf("%q: %q %v, want %q", tc.body, out, err, tc.want)
		}
	}
}

func TestRemoveDuplicateRefusedAndMissing(t *testing.T) {
	if _, _, err := RemoveIndexLine([]byte("- [b](b.md)\n- [B](./b.md)\n"), "b.md", ""); !errors.Is(err, ErrIndexRefused) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, _, err := RemoveIndexLine([]byte("- [a](a.md)\n"), "b.md", ""); !errors.Is(err, ErrIndexLineMissing) {
		t.Fatalf("missing: %v", err)
	}
}

func TestReplaceIndexLine(t *testing.T) {
	out, err := ReplaceIndexLine([]byte("a\n- [b](b.md) new words\nc"), "b.md", "- [b](b.md) recorded")
	if err != nil || string(out) != "a\n- [b](b.md) recorded\nc" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := ReplaceIndexLine([]byte("a\n"), "b.md", "- [b](b.md)"); !errors.Is(err, ErrIndexLineMissing) {
		t.Fatalf("missing: %v", err)
	}
}

func TestEveryOtherByteSurvives(t *testing.T) {
	body := "# Project memory   \n\n" +
		"- [Deploy notes](deploy-notes.md) — how deploys run\n" +
		"Ask before deploying on Fridays.\n" +
		"- [Style](testing-style.md) — prefer table tests  \n" +
		"\t- indented hand note\n" +
		"- [CI](ci-flake.md)\n" +
		"\n" +
		"## Later\n" +
		"trailing prose"
	out, _, err := InsertIndexLine([]byte(body), "- [New](new.md) — invented", "Ask before deploying on Fridays.")
	if err != nil {
		t.Fatal(err)
	}
	cut := len("# Project memory   \n\n- [Deploy notes](deploy-notes.md) — how deploys run\nAsk before deploying on Fridays.\n")
	if string(out[:cut]) != body[:cut] || string(out[cut+len("- [New](new.md) — invented\n"):]) != body[cut:] {
		t.Fatalf("bytes outside the insert changed: %q", out)
	}
	back, _, err := RemoveIndexLine(out, "new.md", "- [New](new.md) — invented")
	if err != nil || string(back) != body {
		t.Fatalf("round trip %q %v", back, err)
	}
}

func TestInvalidUTF8AndNULRefused(t *testing.T) {
	for _, body := range []string{"a\xff\n", "a\x00\n"} {
		if _, err := ParseIndex([]byte(body)); !errors.Is(err, ErrIndexRefused) {
			t.Fatalf("%q: %v", body, err)
		}
	}
}
