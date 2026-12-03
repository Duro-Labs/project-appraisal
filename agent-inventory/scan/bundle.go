package scan

import (
	"io/fs"
	"path/filepath"
	"sort"
)

var skipBundle = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".DS_Store": true}

type BundleFile struct {
	Path, Abs string
	Size      int64
	Mode      uint32
}

// SkillFiles lists every file in the folder that holds skillMD, which is what a tool loads with the skill.
func SkillFiles(skillMD string) ([]BundleFile, error) {
	dir := filepath.Dir(skillMD)
	var out []BundleFile
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skipBundle[d.Name()] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		out = append(out, BundleFile{Path: filepath.ToSlash(rel), Abs: path, Size: info.Size(), Mode: uint32(info.Mode().Perm())})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}
