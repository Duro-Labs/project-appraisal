package scan

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

var skipBundle = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".venv": true, "venv": true, ".DS_Store": true}

func SkipInBundle(name string) bool { return skipBundle[name] }

type BundleFile struct {
	Path, Abs string
	Link      string
	Error     string
	Size      int64
	Mode      uint32
}

// SkillFiles lists every file in the folder that holds skillMD, which is what a tool loads with the skill.
func SkillFiles(skillMD string) ([]BundleFile, error) {
	dir, err := filepath.EvalSymlinks(filepath.Dir(skillMD))
	if err != nil {
		return nil, err
	}
	var out []BundleFile
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			rel, _ := filepath.Rel(dir, path)
			out = append(out, BundleFile{Path: filepath.ToSlash(rel), Error: err.Error()})
			return nil
		}
		if path != dir && skipBundle[d.Name()] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if d.Type()&fs.ModeSymlink != 0 {
			link := BundleFile{Path: filepath.ToSlash(rel)}
			link.Link, _ = os.Readlink(path)
			info, err := os.Stat(path)
			switch {
			case err != nil:
				link.Error = err.Error()
			case info.Mode().IsRegular():
				link.Abs, link.Size, link.Mode = path, info.Size(), uint32(info.Mode().Perm())
			}
			out = append(out, link)
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		out = append(out, BundleFile{Path: filepath.ToSlash(rel), Abs: path, Size: info.Size(), Mode: uint32(info.Mode().Perm())})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}
