package envfs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

var ErrJSONRefused = errors.New("refused")

type JSONKind int

const (
	JSONObject JSONKind = iota
	JSONArray
	JSONString
	JSONNumber
	JSONLiteral
)

type JSONValue struct {
	Kind       JSONKind
	Start, End int
	Members    []JSONMember
	Elems      []*JSONValue
}

type JSONMember struct {
	Key              string
	KeyStart, KeyEnd int
	Value            *JSONValue
}

type JSONDoc struct {
	Src  []byte
	Root *JSONValue
	EOL  string
	Unit string
}

type jsonParser struct {
	src []byte
	i   int
}

func jsonRefuse(msg string) error {
	return fmt.Errorf("%w: %s", ErrJSONRefused, msg)
}

func ParseJSON(src []byte) (*JSONDoc, error) {
	if len(src) == 0 {
		return nil, jsonRefuse("empty file")
	}
	if bytes.HasPrefix(src, []byte{0xef, 0xbb, 0xbf}) {
		return nil, jsonRefuse("byte order mark: unsupported encoding")
	}
	if src[0] == 0 || len(src) > 1 && src[1] == 0 {
		return nil, jsonRefuse("UTF-16 or UTF-32: unsupported encoding")
	}
	if !utf8.Valid(src) {
		return nil, jsonRefuse("not valid UTF-8")
	}
	cr, crlf, lf := bytes.Count(src, []byte("\r")), bytes.Count(src, []byte("\r\n")), bytes.Count(src, []byte("\n"))
	if cr != crlf {
		return nil, jsonRefuse("bare carriage return: mixed line endings")
	}
	if crlf > 0 && crlf != lf {
		return nil, jsonRefuse("mixed line endings")
	}
	d := &JSONDoc{Src: src, EOL: "\n"}
	if crlf > 0 {
		d.EOL = "\r\n"
	}
	p := jsonParser{src: src}
	p.space()
	root, err := p.value(0)
	if err != nil {
		return nil, err
	}
	p.space()
	if p.i < len(src) {
		if src[p.i] == '/' {
			return nil, p.fail("end of file")
		}
		return nil, jsonRefuse(fmt.Sprintf("trailing data after the JSON value at offset %d", p.i))
	}
	if !json.Valid(src) {
		return nil, jsonRefuse("parser disagreement")
	}
	d.Root = root
	if root.Kind == JSONObject && len(root.Members) > 0 {
		if indent, ok := d.lineIndent(root.Members[0].KeyStart); ok {
			base := d.lineStartIndent(root.Start)
			if strings.HasPrefix(indent, base) {
				d.Unit = strings.TrimPrefix(indent, base)
			}
		}
	}
	return d, nil
}

func (p *jsonParser) space() {
	for p.i < len(p.src) {
		switch p.src[p.i] {
		case ' ', '\t', '\r', '\n':
			p.i++
		default:
			return
		}
	}
}

func (p *jsonParser) fail(expected string) error {
	if p.i == len(p.src) {
		return jsonRefuse("malformed JSON: unexpected end of file")
	}
	if p.src[p.i] == '/' {
		return jsonRefuse(fmt.Sprintf("comments are not supported (offset %d)", p.i))
	}
	return jsonRefuse(fmt.Sprintf("malformed JSON at offset %d: expected %s", p.i, expected))
}

func (p *jsonParser) value(depth int) (*JSONValue, error) {
	if depth > 64 {
		return nil, jsonRefuse("nesting deeper than 64")
	}
	if p.i == len(p.src) {
		return nil, p.fail("value")
	}
	switch p.src[p.i] {
	case '{':
		return p.object(depth)
	case '[':
		return p.array(depth)
	case '"':
		start := p.i
		if err := p.str(); err != nil {
			return nil, err
		}
		return &JSONValue{Kind: JSONString, Start: start, End: p.i}, nil
	case 't', 'f', 'n':
		start := p.i
		literal := map[byte]string{'t': "true", 'f': "false", 'n': "null"}[p.src[p.i]]
		if !bytes.HasPrefix(p.src[p.i:], []byte(literal)) {
			return nil, p.fail(literal)
		}
		p.i += len(literal)
		return &JSONValue{Kind: JSONLiteral, Start: start, End: p.i}, nil
	default:
		if p.src[p.i] == '-' || p.src[p.i] >= '0' && p.src[p.i] <= '9' {
			return p.number()
		}
		return nil, p.fail("value")
	}
}

func (p *jsonParser) object(depth int) (*JSONValue, error) {
	v := &JSONValue{Kind: JSONObject, Start: p.i}
	p.i++
	p.space()
	if p.i < len(p.src) && p.src[p.i] == '}' {
		p.i++
		v.End = p.i
		return v, nil
	}
	for {
		if p.i == len(p.src) || p.src[p.i] != '"' {
			return nil, p.fail("object key")
		}
		m := JSONMember{KeyStart: p.i}
		if err := p.str(); err != nil {
			return nil, err
		}
		m.KeyEnd = p.i
		if err := json.Unmarshal(p.src[m.KeyStart:m.KeyEnd], &m.Key); err != nil {
			return nil, jsonRefuse("parser disagreement")
		}
		p.space()
		if p.i == len(p.src) || p.src[p.i] != ':' {
			return nil, p.fail("':'")
		}
		p.i++
		p.space()
		var err error
		m.Value, err = p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		v.Members = append(v.Members, m)
		p.space()
		if p.i < len(p.src) && p.src[p.i] == '}' {
			p.i++
			v.End = p.i
			return v, nil
		}
		if p.i == len(p.src) || p.src[p.i] != ',' {
			return nil, p.fail("',' or '}'")
		}
		p.i++
		p.space()
		if p.i < len(p.src) && p.src[p.i] == '}' {
			return nil, jsonRefuse(fmt.Sprintf("trailing comma at offset %d", p.i))
		}
	}
}

func (p *jsonParser) array(depth int) (*JSONValue, error) {
	v := &JSONValue{Kind: JSONArray, Start: p.i}
	p.i++
	p.space()
	if p.i < len(p.src) && p.src[p.i] == ']' {
		p.i++
		v.End = p.i
		return v, nil
	}
	for {
		e, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		v.Elems = append(v.Elems, e)
		p.space()
		if p.i < len(p.src) && p.src[p.i] == ']' {
			p.i++
			v.End = p.i
			return v, nil
		}
		if p.i == len(p.src) || p.src[p.i] != ',' {
			return nil, p.fail("',' or ']'")
		}
		p.i++
		p.space()
		if p.i < len(p.src) && p.src[p.i] == ']' {
			return nil, jsonRefuse(fmt.Sprintf("trailing comma at offset %d", p.i))
		}
	}
}

func (p *jsonParser) str() error {
	start := p.i
	p.i++
	for p.i < len(p.src) {
		b := p.src[p.i]
		switch b {
		case '"':
			p.i++
			return nil
		case '\\':
			p.i++
			if p.i == len(p.src) {
				return jsonRefuse(fmt.Sprintf("unterminated string at offset %d", start))
			}
			if strings.IndexByte("\"\\/bfnrt", p.src[p.i]) >= 0 {
				p.i++
				continue
			}
			if p.src[p.i] == 'u' {
				p.i++
				for j := 0; j < 4; j++ {
					if p.i == len(p.src) || !isHex(p.src[p.i]) {
						return p.fail("four hexadecimal digits after \\u")
					}
					p.i++
				}
				continue
			}
			return p.fail("valid string escape")
		default:
			if b < 0x20 {
				return jsonRefuse(fmt.Sprintf("control character in string at offset %d", p.i))
			}
			p.i++
		}
	}
	return jsonRefuse(fmt.Sprintf("unterminated string at offset %d", start))
}

func isHex(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}

func (p *jsonParser) number() (*JSONValue, error) {
	start := p.i
	if p.src[p.i] == '-' {
		p.i++
	}
	if p.i == len(p.src) {
		return nil, p.fail("digit")
	}
	if p.src[p.i] == '0' {
		p.i++
	} else {
		if p.src[p.i] < '1' || p.src[p.i] > '9' {
			return nil, p.fail("digit")
		}
		for p.i < len(p.src) && p.src[p.i] >= '0' && p.src[p.i] <= '9' {
			p.i++
		}
	}
	if p.i < len(p.src) && p.src[p.i] == '.' {
		p.i++
		if p.i == len(p.src) || p.src[p.i] < '0' || p.src[p.i] > '9' {
			return nil, p.fail("digit after decimal point")
		}
		for p.i < len(p.src) && p.src[p.i] >= '0' && p.src[p.i] <= '9' {
			p.i++
		}
	}
	if p.i < len(p.src) && (p.src[p.i] == 'e' || p.src[p.i] == 'E') {
		p.i++
		if p.i < len(p.src) && (p.src[p.i] == '+' || p.src[p.i] == '-') {
			p.i++
		}
		if p.i == len(p.src) || p.src[p.i] < '0' || p.src[p.i] > '9' {
			return nil, p.fail("digit in exponent")
		}
		for p.i < len(p.src) && p.src[p.i] >= '0' && p.src[p.i] <= '9' {
			p.i++
		}
	}
	return &JSONValue{Kind: JSONNumber, Start: start, End: p.i}, nil
}

func (d *JSONDoc) Text(v *JSONValue) []byte {
	return d.Src[v.Start:v.End]
}

func (d *JSONDoc) Member(obj *JSONValue, key string) (int, *JSONValue) {
	if obj == nil || obj.Kind != JSONObject {
		return -1, nil
	}
	for i, m := range obj.Members {
		if m.Key == key {
			return i, m.Value
		}
	}
	return -1, nil
}

func (d *JSONDoc) DuplicateKey(obj *JSONValue) (string, bool) {
	if obj == nil || obj.Kind != JSONObject {
		return "", false
	}
	seen := map[string]bool{}
	for _, m := range obj.Members {
		if seen[m.Key] {
			return m.Key, true
		}
		seen[m.Key] = true
	}
	return "", false
}

func (d *JSONDoc) lineIndent(off int) (string, bool) {
	line := bytes.LastIndexByte(d.Src[:off], '\n')
	if line < 0 {
		return "", false
	}
	indent := d.Src[line+1 : off]
	for _, b := range indent {
		if b != ' ' && b != '\t' {
			return "", false
		}
	}
	return string(indent), true
}

func (d *JSONDoc) lineStartIndent(off int) string {
	line := bytes.LastIndexByte(d.Src[:off], '\n') + 1
	end := line
	for end < len(d.Src) && (d.Src[end] == ' ' || d.Src[end] == '\t') {
		end++
	}
	return string(d.Src[line:end])
}

func (d *JSONDoc) childIndent(c *JSONValue) (string, bool) {
	if c.Kind == JSONObject && len(c.Members) > 0 {
		return d.lineIndent(c.Members[len(c.Members)-1].KeyStart)
	}
	if c.Kind == JSONArray && len(c.Elems) > 0 {
		return d.lineIndent(c.Elems[len(c.Elems)-1].Start)
	}
	if d.Unit != "" {
		return d.lineStartIndent(c.Start) + d.Unit, true
	}
	return "", false
}

func (d *JSONDoc) rendered(value []byte, indent string, multiline bool) ([]byte, error) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, value); err != nil {
		return nil, jsonRefuse("invalid inserted JSON value")
	}
	if !multiline || d.Unit == "" {
		return compact.Bytes(), nil
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, compact.Bytes(), indent, d.Unit); err != nil {
		return nil, jsonRefuse("invalid inserted JSON value")
	}
	if d.EOL == "\r\n" {
		return bytes.ReplaceAll(indented.Bytes(), []byte("\n"), []byte("\r\n")), nil
	}
	return indented.Bytes(), nil
}

func (d *JSONDoc) splice(start, end int, with []byte) []byte {
	out := make([]byte, 0, len(d.Src)-(end-start)+len(with))
	out = append(out, d.Src[:start]...)
	out = append(out, with...)
	return append(out, d.Src[end:]...)
}

func (d *JSONDoc) AppendElem(arr *JSONValue, value []byte) ([]byte, error) {
	if arr == nil || arr.Kind != JSONArray {
		return nil, jsonRefuse("target is not an array")
	}
	indent, multiline := d.childIndent(arr)
	child, err := d.rendered(value, indent, multiline)
	if err != nil {
		return nil, err
	}
	n := len(arr.Elems)
	if n == 0 {
		if multiline {
			child = []byte(d.EOL + indent + string(child) + d.EOL + d.lineStartIndent(arr.Start))
		}
		return d.splice(arr.Start+1, arr.End-1, child), nil
	}
	last := arr.Elems[n-1]
	sep := []byte(",")
	if n >= 2 {
		sep = d.Src[arr.Elems[n-2].End:last.Start]
	} else if multiline {
		sep = []byte("," + d.EOL + indent)
	}
	return d.splice(last.End, last.End, append(bytes.Clone(sep), child...)), nil
}

func (d *JSONDoc) AppendMember(obj *JSONValue, key string, value []byte) ([]byte, error) {
	if obj == nil || obj.Kind != JSONObject {
		return nil, jsonRefuse("target is not an object")
	}
	indent, multiline := d.childIndent(obj)
	child, err := d.rendered(value, indent, multiline)
	if err != nil {
		return nil, err
	}
	quoted, err := json.Marshal(key)
	if err != nil {
		return nil, err
	}
	colon := ":"
	n := len(obj.Members)
	if n > 0 {
		last := obj.Members[n-1]
		colon = string(d.Src[last.KeyEnd:last.Value.Start])
	} else if multiline {
		colon = ": "
	}
	member := []byte(string(quoted) + colon + string(child))
	if n == 0 {
		if multiline {
			member = []byte(d.EOL + indent + string(member) + d.EOL + d.lineStartIndent(obj.Start))
		}
		return d.splice(obj.Start+1, obj.End-1, member), nil
	}
	last := obj.Members[n-1]
	sep := []byte(",")
	if n >= 2 {
		sep = d.Src[obj.Members[n-2].Value.End:last.KeyStart]
	} else if multiline {
		sep = []byte("," + d.EOL + indent)
	}
	return d.splice(last.Value.End, last.Value.End, append(bytes.Clone(sep), member...)), nil
}

func (d *JSONDoc) RemoveElem(arr *JSONValue, i int) []byte {
	if arr == nil || arr.Kind != JSONArray || i < 0 || i >= len(arr.Elems) {
		return bytes.Clone(d.Src)
	}
	n := len(arr.Elems)
	if n == 1 {
		return d.splice(arr.Start+1, arr.End-1, nil)
	}
	if i < n-1 {
		return d.splice(arr.Elems[i].Start, arr.Elems[i+1].Start, nil)
	}
	return d.splice(arr.Elems[i-1].End, arr.Elems[i].End, nil)
}

func (d *JSONDoc) RemoveMember(obj *JSONValue, i int) []byte {
	if obj == nil || obj.Kind != JSONObject || i < 0 || i >= len(obj.Members) {
		return bytes.Clone(d.Src)
	}
	n := len(obj.Members)
	if n == 1 {
		return d.splice(obj.Start+1, obj.End-1, nil)
	}
	if i < n-1 {
		return d.splice(obj.Members[i].KeyStart, obj.Members[i+1].KeyStart, nil)
	}
	return d.splice(obj.Members[i-1].Value.End, obj.Members[i].Value.End, nil)
}

func (d *JSONDoc) ReplaceSpan(v *JSONValue, with []byte) []byte {
	return d.splice(v.Start, v.End, with)
}
