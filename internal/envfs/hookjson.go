package envfs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

type HookSchema int

const (
	HooksNested HookSchema = iota
	HooksFlat
)

var ErrHookEntryMissing = errors.New("hook entry not found")

type HookEntryAt struct {
	Event, Matcher string
	Group, Index   int
	Bytes          []byte
	Command        string
}

func HookWhere(event, matcher string) string {
	if matcher == "" {
		return event
	}
	return event + " " + matcher
}

func hookDoc(src []byte) (*JSONDoc, *JSONValue, error) {
	d, err := ParseJSON(src)
	if err != nil {
		return nil, nil, err
	}
	if d.Root.Kind != JSONObject {
		return nil, nil, jsonRefuse("top level is not an object")
	}
	if key, duplicate := d.DuplicateKey(d.Root); duplicate {
		return nil, nil, jsonRefuse(fmt.Sprintf("duplicate key %q at the top level", key))
	}
	_, hooks := d.Member(d.Root, "hooks")
	if hooks != nil {
		if hooks.Kind != JSONObject {
			return nil, nil, jsonRefuse("hooks is not an object")
		}
		if key, duplicate := d.DuplicateKey(hooks); duplicate {
			return nil, nil, jsonRefuse(fmt.Sprintf("duplicate key %q in hooks", key))
		}
	}
	return d, hooks, nil
}

func ListHookEntries(src []byte, schema HookSchema) ([]HookEntryAt, error) {
	d, hooks, err := hookDoc(src)
	if err != nil {
		return nil, err
	}
	var out []HookEntryAt
	if hooks == nil {
		return out, nil
	}
	for _, event := range hooks.Members {
		path := "hooks." + event.Key
		if event.Value.Kind != JSONArray {
			return nil, jsonRefuse(path + " is not a list")
		}
		for group, value := range event.Value.Elems {
			if schema == HooksFlat {
				at, err := hookEntry(d, value, path+fmt.Sprintf("[%d]", group), event.Key, "", -1, group)
				if err != nil {
					return nil, err
				}
				out = append(out, at)
				continue
			}
			groupPath := path + fmt.Sprintf("[%d]", group)
			if value.Kind != JSONObject {
				return nil, jsonRefuse(groupPath + " is not an object")
			}
			if key, duplicate := d.DuplicateKey(value); duplicate {
				return nil, jsonRefuse(fmt.Sprintf("duplicate key %q in %s", key, groupPath))
			}
			matcher := ""
			if _, match := d.Member(value, "matcher"); match != nil {
				if match.Kind != JSONString {
					return nil, jsonRefuse(groupPath + ".matcher is not a string")
				}
				if err := json.Unmarshal(d.Text(match), &matcher); err != nil {
					return nil, jsonRefuse("parser disagreement")
				}
			}
			_, entries := d.Member(value, "hooks")
			if entries == nil {
				continue
			}
			if entries.Kind != JSONArray {
				return nil, jsonRefuse(groupPath + ".hooks is not a list")
			}
			for index, entry := range entries.Elems {
				at, err := hookEntry(d, entry, groupPath+fmt.Sprintf(".hooks[%d]", index), event.Key, matcher, group, index)
				if err != nil {
					return nil, err
				}
				out = append(out, at)
			}
		}
	}
	return out, nil
}

func hookEntry(d *JSONDoc, entry *JSONValue, path, event, matcher string, group, index int) (HookEntryAt, error) {
	if entry.Kind != JSONObject {
		return HookEntryAt{}, jsonRefuse(path + " is not an object")
	}
	if key, duplicate := d.DuplicateKey(entry); duplicate {
		return HookEntryAt{}, jsonRefuse(fmt.Sprintf("duplicate key %q in %s", key, path))
	}
	at := HookEntryAt{Event: event, Matcher: matcher, Group: group, Index: index, Bytes: bytes.Clone(d.Text(entry))}
	if _, command := d.Member(entry, "command"); command != nil && command.Kind == JSONString {
		if err := json.Unmarshal(d.Text(command), &at.Command); err != nil {
			return HookEntryAt{}, jsonRefuse("parser disagreement")
		}
	}
	return at, nil
}

func compactJSON(value []byte) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Compact(&out, value); err != nil {
		return nil, jsonRefuse("invalid hook entry")
	}
	return out.Bytes(), nil
}

func hookGroup(matcher string, entry []byte) []byte {
	if matcher == "" {
		return []byte(`{"hooks":[` + string(entry) + `]}`)
	}
	match, _ := json.Marshal(matcher)
	return []byte(`{"matcher":` + string(match) + `,"hooks":[` + string(entry) + `]}`)
}

func hookEvent(schema HookSchema, matcher string, entry []byte) []byte {
	if schema == HooksFlat {
		return []byte(`[` + string(entry) + `]`)
	}
	return []byte(`[` + string(hookGroup(matcher, entry)) + `]`)
}

func InsertHookEntry(src []byte, schema HookSchema, event, matcher string, entry []byte) (out, written []byte, created string, err error) {
	compact, err := compactJSON(entry)
	if err != nil {
		return nil, nil, "", err
	}
	if src == nil {
		eventName, _ := json.Marshal(event)
		body := []byte(`{"hooks":{` + string(eventName) + `:` + string(hookEvent(schema, matcher, compact)) + `}}`)
		if schema == HooksFlat {
			body = []byte(`{"version":1,"hooks":{` + string(eventName) + `:` + string(hookEvent(schema, matcher, compact)) + `}}`)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, body, "", "  "); err != nil {
			return nil, nil, "", err
		}
		out, created = append(pretty.Bytes(), '\n'), "file"
	} else {
		listed, err := ListHookEntries(src, schema)
		if err != nil {
			return nil, nil, "", err
		}
		for _, at := range listed {
			if at.Event != event || at.Matcher != matcher {
				continue
			}
			current, err := compactJSON(at.Bytes)
			if err != nil {
				return nil, nil, "", err
			}
			if bytes.Equal(current, compact) {
				return nil, nil, "", jsonRefuse("an identical entry is already at " + HookWhere(event, matcher))
			}
		}
		d, hooks, err := hookDoc(src)
		if err != nil {
			return nil, nil, "", err
		}
		eventName, _ := json.Marshal(event)
		switch {
		case hooks == nil:
			value := []byte(`{` + string(eventName) + `:` + string(hookEvent(schema, matcher, compact)) + `}`)
			out, err = d.AppendMember(d.Root, "hooks", value)
			created = "hooks"
		default:
			_, eventList := d.Member(hooks, event)
			if eventList == nil {
				out, err = d.AppendMember(hooks, event, hookEvent(schema, matcher, compact))
				created = "event"
			} else if schema == HooksFlat {
				out, err = d.AppendElem(eventList, compact)
			} else {
				var entries *JSONValue
				for _, group := range eventList.Elems {
					_, match := d.Member(group, "matcher")
					name := ""
					if match != nil {
						json.Unmarshal(d.Text(match), &name)
					}
					_, candidate := d.Member(group, "hooks")
					if name == matcher && candidate != nil {
						entries = candidate
					}
				}
				if entries != nil {
					out, err = d.AppendElem(entries, compact)
				} else {
					out, err = d.AppendElem(eventList, hookGroup(matcher, compact))
					created = "group"
				}
			}
		}
	}
	if err != nil {
		return nil, nil, "", err
	}
	listed, err := ListHookEntries(out, schema)
	if err != nil {
		return nil, nil, "", err
	}
	for i := len(listed) - 1; i >= 0; i-- {
		at := listed[i]
		if at.Event != event || at.Matcher != matcher {
			continue
		}
		got, err := compactJSON(at.Bytes)
		if err != nil {
			return nil, nil, "", err
		}
		if bytes.Equal(got, compact) {
			return out, at.Bytes, created, nil
		}
	}
	return nil, nil, "", jsonRefuse("parser disagreement")
}

func exactHook(src []byte, schema HookSchema, event, matcher string, entry []byte) (HookEntryAt, error) {
	listed, err := ListHookEntries(src, schema)
	if err != nil {
		return HookEntryAt{}, err
	}
	var found HookEntryAt
	count := 0
	for _, at := range listed {
		if at.Event == event && at.Matcher == matcher && bytes.Equal(at.Bytes, entry) {
			found = at
			count++
		}
	}
	if count == 0 {
		return HookEntryAt{}, ErrHookEntryMissing
	}
	if count > 1 {
		return HookEntryAt{}, jsonRefuse(fmt.Sprintf("%d identical entries at %s; remove one by hand", count, HookWhere(event, matcher)))
	}
	return found, nil
}

func hookAt(d *JSONDoc, event string) (*JSONValue, *JSONValue) {
	_, hooks := d.Member(d.Root, "hooks")
	if hooks == nil {
		return nil, nil
	}
	_, eventList := d.Member(hooks, event)
	return hooks, eventList
}

func checkedHookDoc(src []byte, schema HookSchema) (*JSONDoc, error) {
	if _, err := ListHookEntries(src, schema); err != nil {
		return nil, err
	}
	d, _, err := hookDoc(src)
	return d, err
}

func RemoveHookEntry(src []byte, schema HookSchema, event, matcher string, entry []byte, created string) ([]byte, error) {
	at, err := exactHook(src, schema, event, matcher, entry)
	if err != nil {
		return nil, err
	}
	d, err := checkedHookDoc(src, schema)
	if err != nil {
		return nil, err
	}
	_, eventList := hookAt(d, event)
	if schema == HooksFlat {
		src = d.RemoveElem(eventList, at.Index)
	} else {
		_, entries := d.Member(eventList.Elems[at.Group], "hooks")
		src = d.RemoveElem(entries, at.Index)
	}
	d, err = checkedHookDoc(src, schema)
	if err != nil {
		return nil, err
	}
	if schema == HooksNested && (created == "group" || created == "event" || created == "hooks" || created == "file") {
		_, eventList = hookAt(d, event)
		if eventList != nil && at.Group < len(eventList.Elems) {
			group := eventList.Elems[at.Group]
			_, entries := d.Member(group, "hooks")
			clean := entries != nil && len(entries.Elems) == 0
			for _, m := range group.Members {
				if m.Key != "matcher" && m.Key != "hooks" {
					clean = false
				}
			}
			if clean {
				src = d.RemoveElem(eventList, at.Group)
				d, err = checkedHookDoc(src, schema)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	if created == "event" || created == "hooks" || created == "file" {
		hooks, eventList := hookAt(d, event)
		if eventList != nil && len(eventList.Elems) == 0 {
			index, _ := d.Member(hooks, event)
			src = d.RemoveMember(hooks, index)
			d, err = checkedHookDoc(src, schema)
			if err != nil {
				return nil, err
			}
		}
	}
	if created == "hooks" || created == "file" {
		_, hooks := d.Member(d.Root, "hooks")
		if hooks != nil && len(hooks.Members) == 0 {
			index, _ := d.Member(d.Root, "hooks")
			src = d.RemoveMember(d.Root, index)
			d, err = checkedHookDoc(src, schema)
			if err != nil {
				return nil, err
			}
		}
	}
	if created == "file" && (len(d.Root.Members) == 0 || schema == HooksFlat && len(d.Root.Members) == 1 && d.Root.Members[0].Key == "version") {
		return nil, nil
	}
	return src, nil
}

func ReplaceHookEntry(src []byte, schema HookSchema, event, matcher string, old, entry []byte) ([]byte, error) {
	at, err := exactHook(src, schema, event, matcher, old)
	if err != nil {
		return nil, err
	}
	d, err := checkedHookDoc(src, schema)
	if err != nil {
		return nil, err
	}
	_, eventList := hookAt(d, event)
	var value *JSONValue
	if schema == HooksFlat {
		value = eventList.Elems[at.Index]
	} else {
		_, entries := d.Member(eventList.Elems[at.Group], "hooks")
		value = entries.Elems[at.Index]
	}
	out := d.ReplaceSpan(value, entry)
	if _, err := ListHookEntries(out, schema); err != nil {
		return nil, err
	}
	return out, nil
}

func SetHookCommand(entry []byte, command string) ([]byte, error) {
	d, err := ParseJSON(entry)
	if err != nil {
		return nil, err
	}
	if d.Root.Kind != JSONObject {
		return nil, jsonRefuse("entry is not an object")
	}
	if key, duplicate := d.DuplicateKey(d.Root); duplicate {
		return nil, jsonRefuse(fmt.Sprintf("duplicate key %q in entry", key))
	}
	_, current := d.Member(d.Root, "command")
	if current == nil {
		return nil, jsonRefuse("entry has no command")
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(command); err != nil {
		return nil, err
	}
	return d.ReplaceSpan(current, bytes.TrimSuffix(encoded.Bytes(), []byte("\n"))), nil
}
