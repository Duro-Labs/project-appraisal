package scan

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
)

type HookEntry struct {
	Event, Matcher, Command string
	Entry                   json.RawMessage
	Scripts                 []string
}

func HookEntries(tool, configPath string, body []byte) []HookEntry {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return nil
	}
	events := top
	if raw, ok := top["hooks"]; ok {
		var nested map[string]json.RawMessage
		if json.Unmarshal(raw, &nested) != nil {
			return nil
		}
		events = nested
	}
	var out []HookEntry
	for _, event := range slices.Sorted(maps.Keys(events)) {
		var specs []json.RawMessage
		if json.Unmarshal(events[event], &specs) != nil {
			continue
		}
		for _, spec := range specs {
			if tool == "Cursor" {
				if command := commandOf(spec); command != "" {
					resolved := resolveCursorCommand(filepath.Dir(configPath), command)
					out = append(out, HookEntry{Event: event, Command: command, Entry: spec, Scripts: CommandScripts([]string{resolved})})
				}
				continue
			}
			var group struct {
				Matcher string            `json:"matcher"`
				Hooks   []json.RawMessage `json:"hooks"`
			}
			if json.Unmarshal(spec, &group) != nil {
				continue
			}
			for _, hook := range group.Hooks {
				if command := commandOf(hook); command != "" {
					out = append(out, HookEntry{Event: event, Matcher: group.Matcher, Command: command, Entry: hook, Scripts: CommandScripts([]string{command})})
				}
			}
		}
	}
	return out
}

func commandOf(raw json.RawMessage) string {
	var hook struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &hook) != nil {
		return ""
	}
	return hook.Command
}
