package catalog

import (
	"bytes"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"appraisal/internal/api"
	"github.com/pmezard/go-difflib/difflib"
)

type diffFile struct {
	SHA, Link string
	Content   []byte
	Absent    bool
}

func (c *Catalog) Diff(itemID, a, b int64) (api.Diff, error) {
	out := api.Diff{A: a, B: b, Files: []api.FileDiff{}}
	for _, id := range []int64{a, b} {
		var owner int64
		err := c.db.QueryRow(`SELECT item_id FROM catalog_versions WHERE id=?`, id).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) || owner != itemID {
			return out, ErrNotFound
		}
		if err != nil {
			return out, err
		}
	}
	left, err := c.diffFiles(a)
	if err != nil {
		return out, err
	}
	right, err := c.diffFiles(b)
	if err != nil {
		return out, err
	}
	paths := make([]string, 0, len(left)+len(right))
	for path := range left {
		paths = append(paths, path)
	}
	for path := range right {
		if _, exists := left[path]; !exists {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	for _, path := range paths {
		l, leftOK := left[path]
		r, rightOK := right[path]
		file := api.FileDiff{Path: path, Rows: []api.DiffRow{}}
		switch {
		case !leftOK:
			file.Status = "added"
		case !rightOK:
			file.Status = "removed"
		case l.SHA == r.SHA && l.Link == r.Link:
			file.Status = "same"
		default:
			file.Status = "changed"
		}
		if (leftOK && l.Absent) || (rightOK && r.Absent) {
			file.Note = "content not stored"
		} else if (leftOK && (!utf8.Valid(l.Content) || bytes.IndexByte(l.Content, 0) >= 0)) || (rightOK && (!utf8.Valid(r.Content) || bytes.IndexByte(r.Content, 0) >= 0)) {
			file.Binary = true
		} else if file.Status == "changed" {
			file.Rows = sideBySide(strings.Split(string(l.Content), "\n"), strings.Split(string(r.Content), "\n"))
		}
		out.Files = append(out.Files, file)
	}
	return out, nil
}

func (c *Catalog) diffFiles(versionID int64) (map[string]diffFile, error) {
	rows, err := c.db.Query(`SELECT f.path, f.blob_sha, f.link, b.content, b.absent FROM catalog_version_files f JOIN catalog_blobs b ON b.sha=f.blob_sha WHERE f.version_id=?`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]diffFile{}
	for rows.Next() {
		var path string
		var file diffFile
		if err := rows.Scan(&path, &file.SHA, &file.Link, &file.Content, &file.Absent); err != nil {
			return nil, err
		}
		out[path] = file
	}
	return out, rows.Err()
}

func sideBySide(a, b []string) []api.DiffRow {
	rows := []api.DiffRow{}
	for _, op := range difflib.NewMatcher(a, b).GetOpCodes() {
		n := max(op.I2-op.I1, op.J2-op.J1)
		for k := 0; k < n; k++ {
			row := api.DiffRow{Op: map[byte]string{'e': "equal", 'r': "replace", 'd': "delete", 'i': "insert"}[op.Tag]}
			if i := op.I1 + k; i < op.I2 {
				row.Left, row.LeftLine = a[i], i+1
			}
			if j := op.J1 + k; j < op.J2 {
				row.Right, row.RightLine = b[j], j+1
			}
			rows = append(rows, row)
		}
	}
	return rows
}
