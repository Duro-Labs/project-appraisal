package ingest

import (
	"fmt"
	"os"

	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

var MaxBlob int64 = 16 << 20

func DiskFile(name, path string) (catalog.File, error) {
	return diskFile(name, path)
}

func diskFile(name, filePath string) (catalog.File, error) {
	info, err := os.Lstat(filePath)
	if err != nil {
		return catalog.File{}, err
	}
	f := catalog.File{Path: name}
	if info.Mode()&os.ModeSymlink != 0 {
		if f.Link, err = os.Readlink(filePath); err != nil {
			return catalog.File{}, err
		}
		if info, err = os.Stat(filePath); err != nil {
			return catalog.File{}, err
		}
	}
	f.Mode = uint32(info.Mode().Perm())
	if info.Size() > MaxBlob {
		f.Absent, f.Size = true, info.Size()
		f.SHA, err = scan.HashFile(filePath)
		return f, err
	}
	f.Content, err = os.ReadFile(filePath)
	return f, err
}

func SkillFiles(skillMD string) ([]catalog.File, []string, error) {
	listed, err := scan.SkillFiles(skillMD)
	if err != nil && len(listed) == 0 {
		return nil, nil, err
	}
	var files []catalog.File
	var notes []string
	for _, b := range listed {
		switch {
		case b.Abs == "" && b.Link != "":
			notes = append(notes, fmt.Sprintf("link target missing: %s -> %s", b.Path, b.Link))
		case b.Error != "":
			notes = append(notes, fmt.Sprintf("unreadable: %s: %s", b.Path, b.Error))
		case b.Abs != "":
			f, err := diskFile(b.Path, b.Abs)
			if err != nil {
				notes = append(notes, fmt.Sprintf("unreadable: %s: %v", b.Path, err))
				continue
			}
			if f.Link == "" {
				f.Link = b.Link
			}
			files = append(files, f)
		}
	}
	return files, notes, nil
}
