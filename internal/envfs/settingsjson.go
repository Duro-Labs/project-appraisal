package envfs

import (
	"bytes"
	"encoding/json"
	"errors"
)

var ErrSettingMissing = errors.New("setting not found")

type SettingMember struct {
	Setting, Key string
	Value        []byte
}

var settingKinds = map[string]JSONKind{
	"enabledPlugins":   JSONObject,
	"skillOverrides":   JSONObject,
	"claudeMdExcludes": JSONArray,
}

func SettingIsList(setting string) bool { return settingKinds[setting] == JSONArray }

func settingDoc(src []byte, setting string) (*JSONDoc, *JSONValue, error) {
	kind, known := settingKinds[setting]
	if !known {
		return nil, nil, jsonRefuse("unsupported setting " + setting)
	}
	d, err := ParseJSON(src)
	if err != nil {
		return nil, nil, err
	}
	if d.Root.Kind != JSONObject {
		return nil, nil, jsonRefuse("top level is not an object")
	}
	if key, dup := d.DuplicateKey(d.Root); dup {
		return nil, nil, jsonRefuse("duplicate key " + key)
	}
	_, v := d.Member(d.Root, setting)
	if v == nil {
		return d, nil, nil
	}
	if v.Kind != kind {
		return nil, nil, jsonRefuse(setting + " has an unexpected type")
	}
	if key, dup := d.DuplicateKey(v); dup {
		return nil, nil, jsonRefuse("duplicate key " + setting + "." + key)
	}
	if kind == JSONArray {
		seen := map[string]bool{}
		for _, e := range v.Elems {
			var s string
			if e.Kind != JSONString || json.Unmarshal(d.Text(e), &s) != nil {
				return nil, nil, jsonRefuse(setting + " holds a value that is not a string")
			}
			if seen[s] {
				return nil, nil, jsonRefuse("duplicate pattern " + s + " in " + setting)
			}
			seen[s] = true
		}
	}
	return d, v, nil
}

func ListSettingMembers(src []byte, setting string) ([]SettingMember, error) {
	if src == nil {
		if _, ok := settingKinds[setting]; !ok {
			return nil, jsonRefuse("unsupported setting " + setting)
		}
		return nil, nil
	}
	d, v, err := settingDoc(src, setting)
	if err != nil || v == nil {
		return nil, err
	}
	var out []SettingMember
	if v.Kind == JSONArray {
		for _, e := range v.Elems {
			var s string
			json.Unmarshal(d.Text(e), &s)
			out = append(out, SettingMember{Setting: setting, Key: s, Value: bytes.Clone(d.Text(e))})
		}
		return out, nil
	}
	for _, m := range v.Members {
		out = append(out, SettingMember{Setting: setting, Key: m.Key, Value: bytes.Clone(d.Text(m.Value))})
	}
	return out, nil
}

func sameJSON(a, b []byte) bool {
	var x, y bytes.Buffer
	if json.Compact(&x, a) != nil || json.Compact(&y, b) != nil {
		return false
	}
	return bytes.Equal(x.Bytes(), y.Bytes())
}

func settingValue(setting, key string, value []byte) ([]byte, error) {
	if SettingIsList(setting) {
		quoted, _ := json.Marshal(key)
		if len(value) != 0 && !sameJSON(value, quoted) {
			return nil, jsonRefuse("a " + setting + " value must be its pattern")
		}
		return quoted, nil
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, value); err != nil {
		return nil, jsonRefuse("invalid setting value")
	}
	return compact.Bytes(), nil
}

func memberIndex(d *JSONDoc, v *JSONValue, key string) int {
	if v == nil {
		return -1
	}
	if v.Kind == JSONObject {
		i, _ := d.Member(v, key)
		return i
	}
	for i, e := range v.Elems {
		var s string
		if json.Unmarshal(d.Text(e), &s) == nil && s == key {
			return i
		}
	}
	return -1
}

func memberValue(d *JSONDoc, v *JSONValue, i int) *JSONValue {
	if v.Kind == JSONObject {
		return v.Members[i].Value
	}
	return v.Elems[i]
}

// SetSettingMember adds one member (or one pattern for a list setting) and
// reports what it had to create: "", "object" (the setting) or "file".
func SetSettingMember(src []byte, setting, key string, value []byte) (out []byte, created string, err error) {
	value, err = settingValue(setting, key, value)
	if err != nil {
		return nil, "", err
	}
	quotedKey, _ := json.Marshal(key)
	inner := `{` + string(quotedKey) + `:` + string(value) + `}`
	if SettingIsList(setting) {
		inner = `[` + string(value) + `]`
	}
	if src == nil {
		name, _ := json.Marshal(setting)
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, []byte(`{`+string(name)+`:`+inner+`}`), "", "  "); err != nil {
			return nil, "", err
		}
		out, created = append(pretty.Bytes(), '\n'), "file"
	} else {
		d, v, err := settingDoc(src, setting)
		if err != nil {
			return nil, "", err
		}
		switch {
		case v == nil:
			out, err = d.AppendMember(d.Root, setting, []byte(inner))
			created = "object"
		case memberIndex(d, v, key) >= 0:
			return nil, "", jsonRefuse(setting + "." + key + " is already set")
		case v.Kind == JSONArray:
			out, err = d.AppendElem(v, value)
		default:
			out, err = d.AppendMember(v, key, value)
		}
		if err != nil {
			return nil, "", err
		}
	}
	if err := checkMember(out, setting, key, value); err != nil {
		return nil, "", err
	}
	return out, created, nil
}

func checkMember(out []byte, setting, key string, value []byte) error {
	d, v, err := settingDoc(out, setting)
	if err != nil {
		return err
	}
	i := memberIndex(d, v, key)
	if i < 0 || !sameJSON(d.Text(memberValue(d, v, i)), value) {
		return jsonRefuse("parser disagreement")
	}
	return nil
}

// RemoveSettingMember removes the member only when its value matches; it
// also removes what the insert created once that is empty. A removed file
// returns nil.
func RemoveSettingMember(src []byte, setting, key string, value []byte, created string) ([]byte, error) {
	value, err := settingValue(setting, key, value)
	if err != nil {
		return nil, err
	}
	d, v, err := settingDoc(src, setting)
	if err != nil {
		return nil, err
	}
	i := memberIndex(d, v, key)
	if i < 0 || !sameJSON(d.Text(memberValue(d, v, i)), value) {
		return nil, ErrSettingMissing
	}
	if v.Kind == JSONArray {
		src = d.RemoveElem(v, i)
	} else {
		src = d.RemoveMember(v, i)
	}
	if d, v, err = settingDoc(src, setting); err != nil {
		return nil, err
	}
	if (created == "object" || created == "file") && len(v.Members) == 0 && len(v.Elems) == 0 {
		index, _ := d.Member(d.Root, setting)
		src = d.RemoveMember(d.Root, index)
		if d, _, err = settingDoc(src, setting); err != nil {
			return nil, err
		}
	}
	if created == "file" && len(d.Root.Members) == 0 {
		return nil, nil
	}
	return src, nil
}

func ReplaceSettingValue(src []byte, setting, key string, old, value []byte) ([]byte, error) {
	if SettingIsList(setting) {
		return nil, jsonRefuse(setting + " patterns cannot be replaced")
	}
	d, v, err := settingDoc(src, setting)
	if err != nil {
		return nil, err
	}
	i := memberIndex(d, v, key)
	if i < 0 || old != nil && !sameJSON(d.Text(memberValue(d, v, i)), old) {
		return nil, ErrSettingMissing
	}
	value, err = settingValue(setting, key, value)
	if err != nil {
		return nil, err
	}
	out := d.ReplaceSpan(memberValue(d, v, i), value)
	if err := checkMember(out, setting, key, value); err != nil {
		return nil, err
	}
	return out, nil
}
