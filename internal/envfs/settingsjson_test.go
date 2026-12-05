package envfs

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

const settingsWithHooks = `{
  "model": "x",
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/fixture/a.sh"
          },
          {
            "type": "command",
            "command": "/fixture/b.sh",
            "timeout": 10
          }
        ]
      }
    ],
    "SessionStart": [
      {
        "matcher": "*",
        "hooks": [
          {
            "type": "command",
            "command": "bash '/fixture/c.sh' start"
          }
        ]
      }
    ]
  },
  "enabledPlugins": {
    "other@fixture-market": true
  },
  "theme": "dark"
}
`

const plugin = "fixture-plugin@fixture-market"

func TestSettingMemberRoundTrip(t *testing.T) {
	cases := map[string]string{
		"compact":        `{"a":1,"enabledPlugins":{"other@fixture-market":true}}`,
		"pretty2":        settingsWithHooks,
		"tabs":           "{\n\t\"enabledPlugins\": {\n\t\t\"other@fixture-market\": true\n\t}\n}\n",
		"crlf":           strings.ReplaceAll(settingsWithHooks, "\n", "\r\n"),
		"noFinalNewline": strings.TrimSuffix(settingsWithHooks, "\n"),
		"noSetting":      "{\n  \"theme\": \"dark\"\n}\n",
		"emptyObject":    "{\n  \"enabledPlugins\": {}\n}\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			out, created, err := SetSettingMember([]byte(src), "enabledPlugins", plugin, []byte("true"))
			if err != nil {
				t.Fatal(err)
			}
			members, err := ListSettingMembers(out, "enabledPlugins")
			if err != nil {
				t.Fatal(err)
			}
			if last := members[len(members)-1]; last.Key != plugin || string(last.Value) != "true" {
				t.Fatalf("new member is not last: %+v\n%s", members, out)
			}
			if strings.Contains(src, "\r\n") && strings.Count(string(out), "\n") != strings.Count(string(out), "\r\n") {
				t.Fatalf("mixed line endings:\n%q", out)
			}
			back, err := RemoveSettingMember(out, "enabledPlugins", plugin, []byte("true"), created)
			if err != nil {
				t.Fatal(err)
			}
			if string(back) != src {
				t.Fatalf("round trip changed bytes:\n%q\nwant\n%q", back, src)
			}
		})
	}
}

func TestSettingMemberLeavesHookEntriesByteIdentical(t *testing.T) {
	src := []byte(settingsWithHooks)
	before, err := ListHookEntries(src, HooksNested)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := SetSettingMember(src, "enabledPlugins", plugin, []byte("true"))
	if err != nil {
		t.Fatal(err)
	}
	after, err := ListHookEntries(out, HooksNested)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 3 || len(after) != len(before) {
		t.Fatalf("hook entries %d → %d", len(before), len(after))
	}
	for i := range before {
		if !bytes.Equal(before[i].Bytes, after[i].Bytes) {
			t.Fatalf("hook entry %d changed:\n%s\n%s", i, before[i].Bytes, after[i].Bytes)
		}
	}
	cut := strings.Index(settingsWithHooks, `"other@fixture-market": true`) + len(`"other@fixture-market": true`)
	if !bytes.HasPrefix(out, src[:cut]) || !bytes.HasSuffix(out, src[cut:]) {
		t.Fatalf("bytes outside the inserted member changed:\n%s", out)
	}
}

func TestSettingMemberCreatesObjectAndFile(t *testing.T) {
	out, created, err := SetSettingMember(nil, "enabledPlugins", plugin, []byte("false"))
	if err != nil || created != "file" {
		t.Fatalf("created %q, err %v", created, err)
	}
	if want := "{\n  \"enabledPlugins\": {\n    \"" + plugin + "\": false\n  }\n}\n"; string(out) != want {
		t.Fatalf("new file:\n%s", out)
	}
	back, err := RemoveSettingMember(out, "enabledPlugins", plugin, []byte("false"), created)
	if err != nil || back != nil {
		t.Fatalf("removing the created file's only member: %q, %v", back, err)
	}
	src := []byte("{\n  \"theme\": \"dark\"\n}\n")
	out, created, err = SetSettingMember(src, "skillOverrides", "alpha", []byte(`"off"`))
	if err != nil || created != "object" {
		t.Fatalf("created %q, err %v", created, err)
	}
	back, err = RemoveSettingMember(out, "skillOverrides", "alpha", []byte(`"off"`), created)
	if err != nil || string(back) != string(src) {
		t.Fatalf("got %q, %v", back, err)
	}
}

func TestSettingMemberKeepsAHandAddedSibling(t *testing.T) {
	out, created, err := SetSettingMember([]byte("{\n  \"theme\": \"dark\"\n}\n"), "enabledPlugins", plugin, []byte("true"))
	if err != nil {
		t.Fatal(err)
	}
	edited, _, err := SetSettingMember(out, "enabledPlugins", "other@fixture-market", []byte("true"))
	if err != nil {
		t.Fatal(err)
	}
	back, err := RemoveSettingMember(edited, "enabledPlugins", plugin, []byte("true"), created)
	if err != nil {
		t.Fatal(err)
	}
	members, _ := ListSettingMembers(back, "enabledPlugins")
	if len(members) != 1 || members[0].Key != "other@fixture-market" {
		t.Fatalf("hand-added sibling lost: %s", back)
	}
}

func TestSettingMemberRefusals(t *testing.T) {
	cases := map[string]string{
		"duplicate setting":     `{"enabledPlugins":{},"enabledPlugins":{}}`,
		"duplicate member":      `{"enabledPlugins":{"a@b":true,"a@b":false}}`,
		"wrong type":            `{"enabledPlugins":["a@b"]}`,
		"top level array":       `[{"enabledPlugins":{}}]`,
		"trailing data":         `{"enabledPlugins":{}} x`,
		"list holds non-string": `{"claudeMdExcludes":[1]}`,
		"duplicate pattern":     `{"claudeMdExcludes":["/a","/a"]}`,
	}
	for name, src := range cases {
		setting := "enabledPlugins"
		if strings.Contains(src, "claudeMdExcludes") {
			setting = "claudeMdExcludes"
		}
		if _, _, err := SetSettingMember([]byte(src), setting, "x@y", nil); !errors.Is(err, ErrJSONRefused) {
			t.Errorf("%s: err %v, want refusal", name, err)
		}
	}
	if _, _, err := SetSettingMember([]byte(`{"enabledPlugins":{"a@b":true}}`), "enabledPlugins", "a@b", []byte("true")); !errors.Is(err, ErrJSONRefused) {
		t.Errorf("an existing key: err %v, want refusal", err)
	}
	if _, _, err := SetSettingMember([]byte(`{}`), "permissions", "x", []byte("1")); !errors.Is(err, ErrJSONRefused) {
		t.Errorf("unknown setting: err %v, want refusal", err)
	}
}

func TestSettingPatternRoundTrip(t *testing.T) {
	src := []byte("{\n  \"claudeMdExcludes\": [\n    \"/hand/written.md\"\n  ]\n}\n")
	out, created, err := SetSettingMember(src, "claudeMdExcludes", "/fixture/rules/one.md", nil)
	if err != nil || created != "" {
		t.Fatalf("created %q, err %v", created, err)
	}
	members, _ := ListSettingMembers(out, "claudeMdExcludes")
	if len(members) != 2 || members[1].Key != "/fixture/rules/one.md" || string(members[1].Value) != `"/fixture/rules/one.md"` {
		t.Fatalf("members %+v", members)
	}
	back, err := RemoveSettingMember(out, "claudeMdExcludes", "/fixture/rules/one.md", nil, created)
	if err != nil || string(back) != string(src) {
		t.Fatalf("got %q, %v", back, err)
	}
	if _, err := RemoveSettingMember(src, "claudeMdExcludes", "/not/there.md", nil, ""); !errors.Is(err, ErrSettingMissing) {
		t.Fatalf("err %v, want ErrSettingMissing", err)
	}
}

func TestRemoveSettingMemberNeedsExactValue(t *testing.T) {
	src := []byte(`{"enabledPlugins":{"a@b":false}}`)
	if _, err := RemoveSettingMember(src, "enabledPlugins", "a@b", []byte("true"), ""); !errors.Is(err, ErrSettingMissing) {
		t.Fatalf("err %v, want ErrSettingMissing", err)
	}
}

func TestReplaceSettingValue(t *testing.T) {
	src := []byte("{\n  \"enabledPlugins\": {\n    \"a@b\": false,\n    \"c@d\": true\n  }\n}\n")
	out, err := ReplaceSettingValue(src, "enabledPlugins", "a@b", []byte("false"), []byte("true"))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(string(src), `"a@b": false`, `"a@b": true`, 1); string(out) != want {
		t.Fatalf("got\n%s", out)
	}
	if _, err := ReplaceSettingValue(src, "enabledPlugins", "a@b", []byte("true"), []byte("false")); !errors.Is(err, ErrSettingMissing) {
		t.Fatalf("stale old value: err %v", err)
	}
}
