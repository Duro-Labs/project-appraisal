package envfs

import (
	"errors"
	"strings"
	"testing"
)

func TestParseJSONRefusals(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"empty", "", "empty file"},
		{"bom", "\xEF\xBB\xBF{}", "byte order mark: unsupported encoding"},
		{"utf16", "{\x00}\x00", "UTF-16 or UTF-32: unsupported encoding"},
		{"invalid utf8", "{\"a\":\"\xff\"}", "not valid UTF-8"},
		{"line comment", "{\n// note\n}", "comments are not supported (offset 2)"},
		{"block comment", "{/* x */}", "comments are not supported (offset 1)"},
		{"trailing comma in object", `{"a":1,}`, "trailing comma at offset 7"},
		{"trailing comma in array", `{"a":[1,]}`, "trailing comma at offset 8"},
		{"trailing data", "{}\n{}", "trailing data after the JSON value at offset 3"},
		{"mixed endings", "{\r\n\"a\":1\n}", "mixed line endings"},
		{"bare cr", "{\r\"a\":1}", "bare carriage return: mixed line endings"},
		{"control char", "{\"a\":\"x\ty\"}", "control character in string at offset 7"},
		{"leading zero", `{"a":01}`, "malformed JSON at offset 6: expected ',' or '}'"},
		{"unterminated", `{"a":"x`, "unterminated string at offset 5"},
		{"too deep", strings.Repeat("[", 66) + strings.Repeat("]", 66), "nesting deeper than 64"},
	}
	for _, c := range cases {
		_, err := ParseJSON([]byte(c.src))
		if !errors.Is(err, ErrJSONRefused) || !strings.HasSuffix(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

func TestParseJSONSpansAndStyle(t *testing.T) {
	src := "{\r\n  \"a\": [1, {\"b\": null}],\r\n  \"c\": \"\\u00e9\"\r\n}"
	d, err := ParseJSON([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if d.EOL != "\r\n" || d.Unit != "  " {
		t.Fatalf("style %q %q", d.EOL, d.Unit)
	}
	i, a := d.Member(d.Root, "a")
	if i != 0 || string(d.Text(a)) != `[1, {"b": null}]` || len(a.Elems) != 2 {
		t.Fatalf("a = %d %q", i, d.Text(a))
	}
	if _, c := d.Member(d.Root, "c"); string(d.Text(c)) != `"\u00e9"` {
		t.Fatalf("c = %q", d.Text(c))
	}
	compact, err := ParseJSON([]byte(`{"hooks":{}}`))
	if err != nil || compact.Unit != "" || compact.EOL != "\n" {
		t.Fatalf("compact %+v %v", compact, err)
	}
	if _, dup := d.DuplicateKey(d.Root); dup {
		t.Fatal("no duplicates expected")
	}
	dupDoc, _ := ParseJSON([]byte(`{"x":1,"x":2}`))
	if k, dup := dupDoc.DuplicateKey(dupDoc.Root); !dup || k != "x" {
		t.Fatalf("duplicate = %q %v", k, dup)
	}
}

func TestAppendAndRemoveKeepOtherBytes(t *testing.T) {
	src := "{\n  \"list\": [\n    1,\n    2\n  ],\n  \"tail\":\t\"kept\\u0041\" ,\n  \"n\": 1e3\n}"
	d, err := ParseJSON([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	_, list := d.Member(d.Root, "list")
	out, err := d.AppendElem(list, []byte(`{"k":true}`))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"list\": [\n    1,\n    2,\n    {\n      \"k\": true\n    }\n  ],\n  \"tail\":\t\"kept\\u0041\" ,\n  \"n\": 1e3\n}"
	if string(out) != want {
		t.Fatalf("append:\n%s", out)
	}
	d2, err := ParseJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	_, list2 := d2.Member(d2.Root, "list")
	if back := d2.RemoveElem(list2, 2); string(back) != src {
		t.Fatalf("remove:\n%s", back)
	}
}

func TestAppendMemberPreservesCRLFAndEscapesKey(t *testing.T) {
	src := "{\r\n  \"keep\": {\"x\":1}\r\n}\r\n"
	d, err := ParseJSON([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.AppendMember(d.Root, "line\nkey", []byte(`{"a":[1,2]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\r\n  \"keep\": {\"x\":1},\r\n  \"line\\nkey\": {\r\n    \"a\": [\r\n      1,\r\n      2\r\n    ]\r\n  }\r\n}\r\n"
	if string(out) != want {
		t.Fatalf("append:\n%q\nwant:\n%q", out, want)
	}
	if string(d.Src) != src {
		t.Fatal("append modified the parsed source")
	}
	d2, err := ParseJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	if back := d2.RemoveMember(d2.Root, 1); string(back) != src {
		t.Fatalf("remove: %q", back)
	}
}

func TestEmptyContainerSplicesAndFirstRemoval(t *testing.T) {
	d, err := ParseJSON([]byte(`{"a":[],"b":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	_, arr := d.Member(d.Root, "a")
	out, err := d.AppendElem(arr, []byte(`1`))
	if err != nil || string(out) != `{"a":[1],"b":{}}` {
		t.Fatalf("append empty array: %q %v", out, err)
	}
	d2, err := ParseJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	_, arr = d2.Member(d2.Root, "a")
	if back := d2.RemoveElem(arr, 0); string(back) != string(d.Src) {
		t.Fatalf("remove only element: %q", back)
	}
	_, obj := d.Member(d.Root, "b")
	out, err = d.AppendMember(obj, "x", []byte(`false`))
	if err != nil || string(out) != `{"a":[],"b":{"x":false}}` {
		t.Fatalf("append empty object: %q %v", out, err)
	}
	d3, err := ParseJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	_, obj = d3.Member(d3.Root, "b")
	if back := d3.RemoveMember(obj, 0); string(back) != string(d.Src) {
		t.Fatalf("remove only member: %q", back)
	}
}
