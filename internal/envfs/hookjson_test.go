package envfs

import (
	"errors"
	"strings"
	"testing"
)

const nestedSrc = `{
  "permissions": {
    "allow": ["Bash(git status*)"]
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/fixture/hooks/a.sh",
            "timeout": 10
          }
        ]
      }
    ]
  }
}
`

func TestInsertIntoAnExistingGroupAppendsAndRemovesBack(t *testing.T) {
	out, written, created, err := InsertHookEntry([]byte(nestedSrc), HooksNested, "PreToolUse", "Bash", []byte(`{"type":"command","command":"/fixture/hooks/b.sh","timeout":10}`))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(nestedSrc, `            "timeout": 10
          }
        ]`, `            "timeout": 10
          },
          {
            "type": "command",
            "command": "/fixture/hooks/b.sh",
            "timeout": 10
          }
        ]`, 1)
	if string(out) != want || created != "" {
		t.Fatalf("insert (%q):\n%s", created, out)
	}
	if string(written) != "{\n            \"type\": \"command\",\n            \"command\": \"/fixture/hooks/b.sh\",\n            \"timeout\": 10\n          }" {
		t.Fatalf("written %q", written)
	}
	back, err := RemoveHookEntry(out, HooksNested, "PreToolUse", "Bash", written, created)
	if err != nil || string(back) != nestedSrc {
		t.Fatalf("remove: %v\n%s", err, back)
	}
}

func TestInsertAndRemoveANewEventRoundTrips(t *testing.T) {
	out, written, created, err := InsertHookEntry([]byte(nestedSrc), HooksNested, "Stop", "", []byte(`{"type":"command","command":"/fixture/hooks/c.sh"}`))
	if err != nil || created != "event" {
		t.Fatalf("%q %v", created, err)
	}
	want := strings.Replace(nestedSrc, "    ]\n  }\n}\n", `    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/fixture/hooks/c.sh"
          }
        ]
      }
    ]
  }
}
`, 1)
	if string(out) != want {
		t.Fatalf("insert:\n%s", out)
	}
	back, err := RemoveHookEntry(out, HooksNested, "Stop", "", written, created)
	if err != nil || string(back) != nestedSrc {
		t.Fatalf("remove: %v\n%s", err, back)
	}
}

func TestCompactFileStaysOnOneLine(t *testing.T) {
	src := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"~/.claude/hooks/fmt-guard.sh"}]}]}}`
	out, written, created, err := InsertHookEntry([]byte(src), HooksNested, "PreToolUse", "Bash", []byte(`{"type": "command", "command": "/fixture/hooks/b.sh"}`))
	want := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"~/.claude/hooks/fmt-guard.sh"},{"type":"command","command":"/fixture/hooks/b.sh"}]}]}}`
	if err != nil || string(out) != want || string(written) != `{"type":"command","command":"/fixture/hooks/b.sh"}` {
		t.Fatalf("insert %v:\n%s", err, out)
	}
	if back, err := RemoveHookEntry(out, HooksNested, "PreToolUse", "Bash", written, created); err != nil || string(back) != src {
		t.Fatalf("remove %v:\n%s", err, back)
	}
}

func TestCRLFAndMissingFinalNewlineArePreserved(t *testing.T) {
	src := "{\r\n  \"hooks\": {}\r\n}"
	out, written, created, err := InsertHookEntry([]byte(src), HooksNested, "Stop", "", []byte(`{"command":"/fixture/hooks/c.sh"}`))
	want := "{\r\n  \"hooks\": {\r\n    \"Stop\": [\r\n      {\r\n        \"hooks\": [\r\n          {\r\n            \"command\": \"/fixture/hooks/c.sh\"\r\n          }\r\n        ]\r\n      }\r\n    ]\r\n  }\r\n}"
	if err != nil || string(out) != want {
		t.Fatalf("insert %v:\n%q", err, out)
	}
	if back, err := RemoveHookEntry(out, HooksNested, "Stop", "", written, created); err != nil || string(back) != src {
		t.Fatalf("remove %v: %q", err, back)
	}
}

func TestFlatCursorSchema(t *testing.T) {
	src := "{\n  \"version\": 1,\n  \"hooks\": {\n    \"afterFileEdit\": [\n      {\n        \"command\": \"./hooks/format.sh\"\n      }\n    ]\n  }\n}\n"
	entries, err := ListHookEntries([]byte(src), HooksFlat)
	if err != nil || len(entries) != 1 || entries[0].Command != "./hooks/format.sh" || entries[0].Group != -1 {
		t.Fatalf("list %+v %v", entries, err)
	}
	out, written, created, err := InsertHookEntry([]byte(src), HooksFlat, "afterFileEdit", "", []byte(`{"command":"./hooks/lint.sh"}`))
	want := strings.Replace(src, "      }\n    ]", "      },\n      {\n        \"command\": \"./hooks/lint.sh\"\n      }\n    ]", 1)
	if err != nil || string(out) != want {
		t.Fatalf("insert %v:\n%s", err, out)
	}
	if back, err := RemoveHookEntry(out, HooksFlat, "afterFileEdit", "", written, created); err != nil || string(back) != src {
		t.Fatalf("remove %v:\n%s", err, back)
	}
}

func TestNewFileIsCreatedAndRemovedWhole(t *testing.T) {
	out, written, created, err := InsertHookEntry(nil, HooksNested, "Stop", "", []byte(`{"command":"/fixture/hooks/c.sh"}`))
	if err != nil || created != "file" || !strings.HasSuffix(string(out), "}\n") {
		t.Fatalf("%q %v\n%s", created, err, out)
	}
	if back, err := RemoveHookEntry(out, HooksNested, "Stop", "", written, created); err != nil || back != nil {
		t.Fatalf("remove %v: %q", err, back)
	}
}

func TestHookEditorRefusals(t *testing.T) {
	cases := []struct{ src, want string }{
		{`[]`, "top level is not an object"},
		{`{"hooks":{},"hooks":{}}`, `duplicate key "hooks" at the top level`},
		{`{"hooks":[]}`, "hooks is not an object"},
		{`{"hooks":{"PreToolUse":{}}}`, "hooks.PreToolUse is not a list"},
		{`{"hooks":{"PreToolUse":[{"matcher":1,"hooks":[]}]}}`, "hooks.PreToolUse[0].matcher is not a string"},
		{`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"command":"a","command":"b"}]}]}}`, `duplicate key "command" in hooks.PreToolUse[0].hooks[0]`},
	}
	for _, c := range cases {
		if _, err := ListHookEntries([]byte(c.src), HooksNested); !errors.Is(err, ErrJSONRefused) || !strings.HasSuffix(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.src, err, c.want)
		}
	}
	twice := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"command":"/fixture/a.sh"},{"command":"/fixture/a.sh"}]}]}}`
	if _, err := RemoveHookEntry([]byte(twice), HooksNested, "PreToolUse", "Bash", []byte(`{"command":"/fixture/a.sh"}`), ""); err == nil || !strings.HasSuffix(err.Error(), "2 identical entries at PreToolUse Bash; remove one by hand") {
		t.Fatalf("ambiguous remove: %v", err)
	}
	if _, err := RemoveHookEntry([]byte(nestedSrc), HooksNested, "PreToolUse", "Bash", []byte(`{"command":"/fixture/x.sh"}`), ""); !errors.Is(err, ErrHookEntryMissing) {
		t.Fatalf("missing remove: %v", err)
	}
	if _, _, _, err := InsertHookEntry([]byte(twice), HooksNested, "PreToolUse", "Bash", []byte(`{"command": "/fixture/a.sh"}`)); err == nil || !strings.HasSuffix(err.Error(), "an identical entry is already at PreToolUse Bash") {
		t.Fatalf("duplicate insert: %v", err)
	}
}

func TestReplaceAndSetCommand(t *testing.T) {
	entries, _ := ListHookEntries([]byte(nestedSrc), HooksNested)
	old := entries[0].Bytes
	moved, err := SetHookCommand(old, "/fixture/elsewhere/a.sh")
	if err != nil || string(moved) != strings.Replace(string(old), "/fixture/hooks/a.sh", "/fixture/elsewhere/a.sh", 1) {
		t.Fatalf("set command %v: %s", err, moved)
	}
	out, err := ReplaceHookEntry([]byte(nestedSrc), HooksNested, "PreToolUse", "Bash", old, moved)
	if err != nil || string(out) != strings.Replace(nestedSrc, "/fixture/hooks/a.sh", "/fixture/elsewhere/a.sh", 1) {
		t.Fatalf("replace %v:\n%s", err, out)
	}
}

func TestInsertCreatesAndCleansUpOnlyItsStructure(t *testing.T) {
	cases := []struct {
		name, src, event, matcher, created string
		schema                             HookSchema
	}{
		{"new group", `{"hooks":{"Stop":[]},"other":1}`, "Stop", "Bash", "group", HooksNested},
		{"new hooks", `{"other":1}`, "Stop", "", "hooks", HooksNested},
		{"flat event", `{"version":1,"hooks":{},"other":1}`, "afterFileEdit", "", "event", HooksFlat},
		{"flat file", "", "afterFileEdit", "", "file", HooksFlat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var src []byte
			if tc.src != "" {
				src = []byte(tc.src)
			}
			out, written, created, err := InsertHookEntry(src, tc.schema, tc.event, tc.matcher, []byte(`{"command":"/fixture/a.sh"}`))
			if err != nil || created != tc.created {
				t.Fatalf("insert created %q, error %v", created, err)
			}
			back, err := RemoveHookEntry(out, tc.schema, tc.event, tc.matcher, written, created)
			if err != nil || string(back) != string(src) {
				t.Fatalf("remove %v: %q, want %q", err, back, src)
			}
		})
	}
}
