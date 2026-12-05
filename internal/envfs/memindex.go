package envfs

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	ErrIndexRefused     = errors.New("memory index refused")
	ErrIndexLineMissing = errors.New("no index line links the file")
)

type IndexLine struct {
	N          int
	Text       string
	Start, End int
	Links      []string
}

var indexLink = regexp.MustCompile(`\]\(([^()\s]+)\)`)

func indexTarget(target string) string {
	target = strings.TrimPrefix(target, "./")
	if target == "" || strings.Contains(target, "/") || strings.Contains(target, ":") || path.Ext(target) != ".md" {
		return ""
	}
	return target
}

func indexEOL(body []byte) string {
	if i := bytes.IndexByte(body, '\n'); i > 0 && body[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

func ParseIndex(body []byte) ([]IndexLine, error) {
	if !utf8.Valid(body) {
		return nil, fmt.Errorf("%w: not UTF-8", ErrIndexRefused)
	}
	if bytes.IndexByte(body, 0) >= 0 {
		return nil, fmt.Errorf("%w: holds a NUL byte", ErrIndexRefused)
	}
	eol := indexEOL(body)
	var lines []IndexLine
	for start := 0; start < len(body); {
		end, text := len(body), body[start:]
		if i := bytes.IndexByte(body[start:], '\n'); i >= 0 {
			end, text = start+i+1, body[start:start+i]
			crlf := len(text) > 0 && text[len(text)-1] == '\r'
			if crlf != (eol == "\r\n") {
				return nil, fmt.Errorf("%w: mixes CRLF and LF line endings", ErrIndexRefused)
			}
			if crlf {
				text = text[:len(text)-1]
			}
		}
		l := IndexLine{N: len(lines), Text: string(text), Start: start, End: end}
		for _, m := range indexLink.FindAllStringSubmatch(l.Text, -1) {
			if target := indexTarget(m[1]); target != "" {
				l.Links = append(l.Links, target)
			}
		}
		lines = append(lines, l)
		start = end
	}
	return lines, nil
}

func IndexLinksTo(lines []IndexLine, file string) []IndexLine {
	var out []IndexLine
	for _, l := range lines {
		for _, link := range l.Links {
			if link == file {
				out = append(out, l)
				break
			}
		}
	}
	return out
}

func uniqueLink(body []byte, file string) (IndexLine, []IndexLine, error) {
	lines, err := ParseIndex(body)
	if err != nil {
		return IndexLine{}, nil, err
	}
	found := IndexLinksTo(lines, file)
	switch len(found) {
	case 0:
		return IndexLine{}, lines, fmt.Errorf("%w: %s", ErrIndexLineMissing, file)
	case 1:
		return found[0], lines, nil
	}
	return IndexLine{}, lines, fmt.Errorf("%w: %d lines link %s", ErrIndexRefused, len(found), file)
}

func InsertIndexLine(body []byte, line, after string) ([]byte, int, error) {
	if strings.ContainsAny(line, "\r\n") {
		return nil, 0, fmt.Errorf("%w: an index line cannot hold a line break", ErrIndexRefused)
	}
	lines, err := ParseIndex(body)
	if err != nil {
		return nil, 0, err
	}
	for _, m := range indexLink.FindAllStringSubmatch(line, -1) {
		if target := indexTarget(m[1]); target != "" && len(IndexLinksTo(lines, target)) > 0 {
			return nil, 0, fmt.Errorf("%w: a line already links %s", ErrIndexRefused, target)
		}
	}
	eol := indexEOL(body)
	anchor := -1
	if after != "" {
		for i, l := range lines {
			if l.Text == after {
				if anchor >= 0 {
					anchor = -1
					break
				}
				anchor = i
			}
		}
	}
	if anchor < 0 && len(lines) > 0 {
		anchor = len(lines) - 1
	}
	if anchor < 0 {
		return []byte(line + eol), 0, nil
	}
	a := lines[anchor]
	var out []byte
	if a.End == len(body) && !bytes.HasSuffix(body, []byte("\n")) {
		out = append(append(bytes.Clone(body), eol...), line...)
	} else {
		out = append(append(append(append([]byte{}, body[:a.End]...), line...), eol...), body[a.End:]...)
	}
	return out, anchor + 1, nil
}

func RemoveIndexLine(body []byte, file, want string) ([]byte, string, error) {
	l, lines, err := uniqueLink(body, file)
	if err != nil {
		return nil, "", err
	}
	if want != "" && l.Text != want {
		return nil, "", fmt.Errorf("%w: the line linking %s was reworded", ErrIndexRefused, file)
	}
	start, end := l.Start, l.End
	if end == len(body) && !bytes.HasSuffix(body, []byte("\n")) && l.N > 0 {
		start = lines[l.N-1].End - len(indexEOL(body))
	}
	return append(append([]byte{}, body[:start]...), body[end:]...), l.Text, nil
}

func ReplaceIndexLine(body []byte, file, text string) ([]byte, error) {
	if strings.ContainsAny(text, "\r\n") {
		return nil, fmt.Errorf("%w: an index line cannot hold a line break", ErrIndexRefused)
	}
	l, _, err := uniqueLink(body, file)
	if err != nil {
		return nil, err
	}
	stop := l.Start + len(l.Text)
	return append(append(append([]byte{}, body[:l.Start]...), text...), body[stop:]...), nil
}
