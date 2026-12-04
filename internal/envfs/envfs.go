package envfs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	BlockStart = "# >>> project-appraisal"
	BlockEnd   = "# <<< project-appraisal"
)

type State struct {
	Type string
	SHA  string
	Mode uint32
	Link string
	Hash string
}

func Stat(path string) (State, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return State{Type: "absent"}, nil
	}
	if err != nil {
		return State{}, err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return State{}, err
		}
		return State{Type: "link", Link: target, Hash: "link:" + target}, nil
	case info.Mode().IsRegular():
		body, err := os.ReadFile(path)
		if err != nil {
			return State{}, err
		}
		sum := sha256.Sum256(body)
		sha := hex.EncodeToString(sum[:])
		mode := uint32(info.Mode().Perm())
		return State{Type: "file", SHA: sha, Mode: mode, Hash: fmt.Sprintf("file:%s:%o", sha, mode)}, nil
	case info.IsDir():
		hash, err := TreeHash(path)
		if err != nil {
			return State{}, err
		}
		return State{Type: "dir", Hash: "dir:" + hash}, nil
	}
	return State{}, fmt.Errorf("%s: unsupported file type %s", path, info.Mode().Type())
}

func TreeHash(root string) (string, error) {
	var records []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		entry := "dir"
		if !d.IsDir() {
			st, err := Stat(path)
			if err != nil {
				return err
			}
			entry = st.Hash
		}
		records = append(records, filepath.ToSlash(rel)+"\x00"+entry+"\x00")
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(records)
	sum := sha256.Sum256([]byte(strings.Join(records, "")))
	return hex.EncodeToString(sum[:]), nil
}

func refuseLinkedParent(path string) error {
	parent := filepath.Dir(path)
	info, err := os.Lstat(parent)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, _ := os.Readlink(parent)
		return fmt.Errorf("%s: linked to %s: take over or unlink first", parent, target)
	}
	return nil
}

func WriteFile(path string, content []byte, mode uint32) error {
	if err := refuseLinkedParent(path); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".appraisal-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(os.FileMode(mode & 0o777)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func WriteLink(path, target string) error {
	if err := refuseLinkedParent(path); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), fmt.Sprintf(".%s.appraisal-%d", filepath.Base(path), os.Getpid()))
	os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func CopyTree(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s: already exists", dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := refuseLinkedParent(dst); err != nil {
		return err
	}
	return copyEntry(src, dst)
}

func copyEntry(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case info.Mode().IsRegular():
		body, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return WriteFile(dst, body, uint32(info.Mode().Perm()))
	case info.IsDir():
		if err := os.Mkdir(dst, 0o755); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyEntry(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return os.Chmod(dst, info.Mode().Perm())
	}
	return fmt.Errorf("%s: unsupported file type %s", src, info.Mode().Type())
}

func SetBlock(file string, lines []string) error {
	mode := uint32(0o644)
	var text string
	info, err := os.Lstat(file)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(file)
			return fmt.Errorf("%s: linked to %s: take over or unlink first", file, target)
		}
		body, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		text = string(body)
		mode = uint32(info.Mode().Perm())
	case errors.Is(err, fs.ErrNotExist):
		if len(lines) == 0 {
			return nil
		}
		if err := mkdirAllNoLinks(filepath.Dir(file)); err != nil {
			return err
		}
	default:
		return err
	}
	text, err = removeBlock(text)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if len(lines) > 0 {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += BlockStart + "\n" + strings.Join(lines, "\n") + "\n" + BlockEnd + "\n"
	}
	return WriteFile(file, []byte(text), mode)
}

func mkdirAllNoLinks(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(dir)
			return fmt.Errorf("%s: linked to %s: take over or unlink first", dir, target)
		}
		return nil
	}
	if err := mkdirAllNoLinks(filepath.Dir(dir)); err != nil {
		return err
	}
	return os.Mkdir(dir, 0o755)
}

func removeBlock(text string) (string, error) {
	start := -1
	for i := 0; i < len(text); {
		end := strings.IndexByte(text[i:], '\n')
		line, next := text[i:], len(text)
		if end >= 0 {
			line, next = text[i:i+end], i+end+1
		}
		if start < 0 && line == BlockStart {
			start = i
		} else if start >= 0 && line == BlockEnd {
			return text[:start] + text[next:], nil
		}
		i = next
	}
	if start >= 0 {
		return "", fmt.Errorf("unterminated managed block: no %q line", BlockEnd)
	}
	return text, nil
}
