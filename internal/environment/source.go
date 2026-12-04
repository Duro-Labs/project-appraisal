package environment

import (
	"errors"
	"io/fs"

	"appraisal/internal/catalog"
)

type sourceRead struct {
	Path      string
	State     string
	Files     []catalog.File
	Notes     []string
	Digest    string
	VersionID int64
}

func (e *Env) sourceStatus(item catalog.ItemInfo) (sourceRead, error) {
	path, err := e.Catalog.ItemSource(item.ID)
	if err != nil || path == "" {
		return sourceRead{}, err
	}
	out := sourceRead{Path: path}
	latest, err := e.Catalog.LatestVersion(item.ID)
	if err != nil {
		return out, err
	}
	previous, err := e.Catalog.VersionFiles(latest)
	if err != nil {
		return out, err
	}
	files, notes, err := readRoot(path, previous)
	if errors.Is(err, errSkillGone) || errors.Is(err, fs.ErrNotExist) {
		out.State = "missing"
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Files, out.Notes, out.Digest = files, notes, catalog.Digest(files)
	out.VersionID, err = e.Catalog.VersionByDigest(item.ID, out.Digest)
	if errors.Is(err, catalog.ErrNotFound) {
		out.VersionID, err = 0, nil
	}
	if err != nil {
		return out, err
	}
	out.State = "newer"
	if out.VersionID == latest {
		out.State = "same"
	}
	return out, nil
}

func behind(src sourceRead, p catalog.Placement) bool {
	return src.State != "" && src.State != "missing" && (src.VersionID == 0 || src.VersionID != p.VersionID)
}
