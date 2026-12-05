package backup

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

const catalogConflict = "catalog rows"

type Store struct {
	Root    string
	Catalog *catalog.Catalog
	Now     func() time.Time

	beforeWrites func()
	afterPutBack func(path string)
}

type Run struct {
	ID, Action, Dir string

	store     Store
	createdAt time.Time
	before    catalog.Snapshot
	kept      []kept
	seen      map[string]bool
	restores  string
	claim     string
}

type anchor struct{ dir, real string }

type kept struct {
	seq    int
	path   string
	backup string
	before envfs.State
	anchor anchor
}

type PathState struct {
	Path, BackupPath string
	Before, After    envfs.State

	anchor anchor
}

type RunInfo struct {
	ID, Action, Dir, RestoredBy string
	CreatedAt                   time.Time
	Finished                    bool
	Paths                       []PathState
}

type RestorePlan struct {
	Run       RunInfo
	Conflicts []string
}

type manifestPath struct {
	Path       string
	Before     envfs.State
	BackupFile string
	After      envfs.State
}

type manifest struct {
	Run       string
	Action    string
	CreatedAt time.Time
	Paths     []manifestPath
}

func RootFor(dataDir string) string { return filepath.Join(dataDir, "backups") }

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s Store) db() *sql.DB { return s.Catalog.DB() }

func newID(now time.Time) (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:]), nil
}

func (s Store) PlanDir(action string) (string, error) {
	id, err := newID(s.now())
	if err != nil {
		return "", err
	}
	return filepath.Join(s.Root, action, id), nil
}

func (s Store) Begin(action string, request any, before catalog.Snapshot) (*Run, error) {
	if action == "" || strings.ContainsAny(action, `/\`) || strings.HasPrefix(action, ".") {
		return nil, fmt.Errorf("backup action %q", action)
	}
	now := s.now()
	id, err := newID(now)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(s.Root, action, id)
	for _, d := range []string{s.Root, filepath.Join(s.Root, action), dir, filepath.Join(dir, "files")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	for _, d := range []string{dir, filepath.Join(dir, "files")} {
		if err := os.Chmod(d, 0o700); err != nil {
			return nil, err
		}
	}
	req, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	dbBefore, err := json.Marshal(before)
	if err != nil {
		return nil, err
	}
	if _, err := s.db().Exec(`INSERT INTO catalog_backup_runs(run, action, dir, request, db_before, created_at) VALUES(?,?,?,?,?,?)`,
		id, action, dir, string(req), string(dbBefore), now.Unix()); err != nil {
		return nil, err
	}
	return &Run{ID: id, Action: action, Dir: dir, store: s, createdAt: now, before: before, seen: map[string]bool{}}, nil
}

func (r *Run) Keep(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if r.seen[path] {
		return nil
	}
	st, err := envfs.Stat(path)
	if err != nil {
		return err
	}
	a, err := anchorOf(path)
	if err != nil {
		return err
	}
	seq := len(r.kept) + 1
	backup := ""
	if st.Type != "absent" {
		backup = filepath.Join(r.Dir, "files", strconv.Itoa(seq))
		if err := envfs.CopyTree(path, backup); err != nil {
			return fmt.Errorf("back up %s: %w", path, err)
		}
	}
	if _, err := r.store.db().Exec(`INSERT INTO catalog_backups(run, seq, path, before_type, backup_path, before_hash, anchor, anchor_real) VALUES(?,?,?,?,?,?,?,?)`,
		r.ID, seq, path, st.Type, backup, st.Hash, a.dir, a.real); err != nil {
		return err
	}
	r.kept = append(r.kept, kept{seq: seq, path: path, backup: backup, before: st, anchor: a})
	r.seen[path] = true
	return nil
}

func (r *Run) Release(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	last := len(r.kept) - 1
	if last < 0 || r.kept[last].path != path {
		return fmt.Errorf("release %s: not the last kept path", path)
	}
	if _, err := r.store.db().Exec(`DELETE FROM catalog_backups WHERE run=? AND seq=?`, r.ID, r.kept[last].seq); err != nil {
		return err
	}
	r.kept = r.kept[:last]
	delete(r.seen, path)
	return nil
}

func (r *Run) Finish() error {
	after, err := r.store.Catalog.SnapshotPlacements(r.before.Keys, r.before.Workspaces)
	if err != nil {
		return err
	}
	if err := r.store.Catalog.SnapshotSources(&after, r.before.SourceIDs); err != nil {
		return err
	}
	dbAfter, err := json.Marshal(after)
	if err != nil {
		return err
	}
	m := manifest{Run: r.ID, Action: r.Action, CreatedAt: r.createdAt.UTC(), Paths: []manifestPath{}}
	states := make([]envfs.State, len(r.kept))
	for i, k := range r.kept {
		if states[i], err = envfs.Stat(k.path); err != nil {
			return err
		}
		rel := ""
		if k.backup != "" {
			rel = filepath.ToSlash(filepath.Join("files", strconv.Itoa(k.seq)))
		}
		m.Paths = append(m.Paths, manifestPath{Path: k.path, Before: k.before, BackupFile: rel, After: states[i]})
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "manifest.json"), append(body, '\n'), 0o600); err != nil {
		return err
	}
	tx, err := r.store.db().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, k := range r.kept {
		if _, err := tx.Exec(`UPDATE catalog_backups SET after_type=?, after_hash=? WHERE run=? AND seq=?`, states[i].Type, states[i].Hash, r.ID, k.seq); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE catalog_backup_runs SET db_after=?, finished_at=? WHERE run=?`, string(dbAfter), r.store.now().Unix(), r.ID); err != nil {
		return err
	}
	if r.restores != "" {
		res, err := tx.Exec(`UPDATE catalog_backup_runs SET restored_by=? WHERE run=? AND restored_by=?`, r.ID, r.restores, r.claim)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("run %s: lost the restore claim", r.restores)
		}
	}
	return tx.Commit()
}

func (r *Run) Abort() error {
	var errs []error
	for i := len(r.kept) - 1; i >= 0; i-- {
		k := r.kept[i]
		if err := putBack(k.path, k.before.Type, k.backup, k.anchor); err != nil {
			errs = append(errs, err)
		}
		if r.store.afterPutBack != nil {
			r.store.afterPutBack(k.path)
		}
	}
	if err := r.store.Catalog.RestoreSnapshot(r.before); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return fmt.Errorf("abort %s: %w", r.ID, errors.Join(errs...))
	}
	return r.markAborted()
}

func nearestExisting(dir string) (string, error) {
	for {
		_, err := os.Lstat(dir)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, nil
		}
		dir = parent
	}
}

func anchorOf(path string) (anchor, error) {
	dir, err := nearestExisting(filepath.Dir(path))
	if err != nil {
		return anchor{}, err
	}
	real, err := filepath.EvalSymlinks(dir)
	return anchor{dir: dir, real: real}, err
}

func linkedErr(path, target string) error {
	return fmt.Errorf("%s: linked to %s: take over or unlink first", path, target)
}

func checkAnchor(path string, a anchor) error {
	e, err := nearestExisting(a.dir)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(e)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	rel, err := filepath.Rel(e, a.dir)
	if err != nil {
		return err
	}
	if resolved := filepath.Join(real, rel); resolved != a.real {
		return linkedErr(path, resolved)
	}
	prefix := e
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	for d := filepath.Dir(path); strings.HasPrefix(d, prefix); d = filepath.Dir(d) {
		info, err := os.Lstat(d)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(d)
			return linkedErr(path, target)
		}
	}
	return nil
}

func putBack(path, beforeType, backup string, a anchor) error {
	if err := checkAnchor(path, a); err != nil {
		return err
	}
	if beforeType == "absent" {
		return os.RemoveAll(path)
	}
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	suffix, err := newID(time.Now())
	if err != nil {
		return err
	}
	tmp := filepath.Join(parent, "."+filepath.Base(path)+".appraisal-restore-"+suffix)
	if err := envfs.CopyTree(backup, tmp); err != nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("put back %s: %w", path, err)
	}
	if info, err := os.Lstat(path); err == nil {
		if info.IsDir() || typeOf(info) != beforeType {
			if err := os.RemoveAll(path); err != nil {
				os.RemoveAll(tmp)
				return err
			}
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	return nil
}

func (s Store) List() ([]RunInfo, error) {
	rows, err := s.db().Query(`SELECT run FROM catalog_backup_runs ORDER BY created_at DESC, rowid DESC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []RunInfo{}
	for _, id := range ids {
		info, err := s.Get(id)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

func (s Store) Get(id string) (RunInfo, error) {
	info, _, err := s.get(id)
	return info, err
}

type runRow struct {
	dbBefore, dbAfter string
}

func (s Store) get(id string) (RunInfo, runRow, error) {
	var info RunInfo
	var row runRow
	var created, finished int64
	err := s.db().QueryRow(`SELECT run, action, dir, restored_by, created_at, finished_at, db_before, db_after FROM catalog_backup_runs WHERE run=?`, id).
		Scan(&info.ID, &info.Action, &info.Dir, &info.RestoredBy, &created, &finished, &row.dbBefore, &row.dbAfter)
	if errors.Is(err, sql.ErrNoRows) {
		return info, row, catalog.ErrNotFound
	}
	if err != nil {
		return info, row, err
	}
	info.CreatedAt = time.Unix(created, 0).UTC()
	info.Finished = finished != 0
	rows, err := s.db().Query(`SELECT path, backup_path, before_type, before_hash, after_type, after_hash, anchor, anchor_real FROM catalog_backups WHERE run=? ORDER BY seq`, id)
	if err != nil {
		return info, row, err
	}
	defer rows.Close()
	info.Paths = []PathState{}
	for rows.Next() {
		var p PathState
		if err := rows.Scan(&p.Path, &p.BackupPath, &p.Before.Type, &p.Before.Hash, &p.After.Type, &p.After.Hash, &p.anchor.dir, &p.anchor.real); err != nil {
			return info, row, err
		}
		info.Paths = append(info.Paths, p)
	}
	return info, row, rows.Err()
}

func (s Store) PlanRestore(id string) (RestorePlan, error) {
	info, row, err := s.get(id)
	if err != nil {
		return RestorePlan{}, err
	}
	plan := RestorePlan{Run: info, Conflicts: []string{}}
	if !info.Finished {
		return plan, nil
	}
	for _, p := range info.Paths {
		st, err := envfs.Stat(p.Path)
		if err != nil {
			return plan, err
		}
		if st.Type != p.After.Type || st.Hash != p.After.Hash {
			plan.Conflicts = append(plan.Conflicts, p.Path)
		}
	}
	var before catalog.Snapshot
	if err := json.Unmarshal([]byte(row.dbBefore), &before); err != nil {
		return plan, fmt.Errorf("run %s db_before: %w", id, err)
	}
	now, err := s.Catalog.SnapshotPlacements(before.Keys, before.Workspaces)
	if err != nil {
		return plan, err
	}
	if err := s.Catalog.SnapshotSources(&now, before.SourceIDs); err != nil {
		return plan, err
	}
	current, err := json.Marshal(now)
	if err != nil {
		return plan, err
	}
	if string(current) != row.dbAfter {
		plan.Conflicts = append(plan.Conflicts, catalogConflict)
	}
	return plan, nil
}

func (s Store) Restore(id string) (string, error) {
	plan, err := s.PlanRestore(id)
	if err != nil {
		return "", err
	}
	old := plan.Run
	switch {
	case !old.Finished:
		return "", fmt.Errorf("run %s did not finish", id)
	case old.RestoredBy != "":
		return "", fmt.Errorf("run %s was already restored by %s", id, old.RestoredBy)
	case len(plan.Conflicts) > 0:
		return "", fmt.Errorf("run %s: changed since the run: %s", id, strings.Join(plan.Conflicts, ", "))
	}
	if s.beforeWrites != nil {
		s.beforeWrites()
	}
	token, err := newID(s.now())
	if err != nil {
		return "", err
	}
	claim := "restoring:" + token
	res, err := s.db().Exec(`UPDATE catalog_backup_runs SET restored_by=? WHERE run=? AND restored_by='' AND finished_at<>0`, claim, id)
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return "", fmt.Errorf("run %s is being restored or was already restored", id)
	}
	newRun, err := s.restoreClaimed(id, claim)
	if err != nil {
		if _, rerr := s.db().Exec(`UPDATE catalog_backup_runs SET restored_by='' WHERE run=? AND restored_by=?`, id, claim); rerr != nil {
			return "", errors.Join(err, rerr)
		}
		return "", err
	}
	return newRun, nil
}

func (s Store) restoreClaimed(id, claim string) (string, error) {
	old, row, err := s.get(id)
	if err != nil {
		return "", err
	}
	var before catalog.Snapshot
	if err := json.Unmarshal([]byte(row.dbBefore), &before); err != nil {
		return "", fmt.Errorf("run %s db_before: %w", id, err)
	}
	current, err := s.Catalog.SnapshotPlacements(before.Keys, before.Workspaces)
	if err != nil {
		return "", err
	}
	if err := s.Catalog.SnapshotSources(&current, before.SourceIDs); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(current)
	if err != nil {
		return "", err
	}
	if string(encoded) != row.dbAfter {
		return "", fmt.Errorf("run %s: changed since the run: %s", id, catalogConflict)
	}
	run, err := s.Begin("restore", map[string]string{"Run": id}, current)
	if err != nil {
		return "", err
	}
	run.restores, run.claim = id, claim
	if err := s.prepareRestore(run, old); err != nil {
		return "", errors.Join(err, run.markAborted())
	}
	if err := s.writeRestore(run, old, before); err != nil {
		if aerr := run.Abort(); aerr != nil {
			return "", errors.Join(err, aerr)
		}
		return "", err
	}
	return run.ID, nil
}

func (r *Run) markAborted() error {
	_, err := r.store.db().Exec(`UPDATE catalog_backup_runs SET restored_by='abort' WHERE run=?`, r.ID)
	return err
}

func (s Store) prepareRestore(run *Run, old RunInfo) error {
	for _, p := range old.Paths {
		if err := run.Keep(p.Path); err != nil {
			return err
		}
		now := run.kept[len(run.kept)-1].before
		if now.Type != p.After.Type || now.Hash != p.After.Hash {
			return fmt.Errorf("run %s: changed since the run: %s", old.ID, p.Path)
		}
	}
	for _, p := range old.Paths {
		if err := checkAnchor(p.Path, p.anchor); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) writeRestore(run *Run, old RunInfo, before catalog.Snapshot) error {
	for i := len(old.Paths) - 1; i >= 0; i-- {
		p := old.Paths[i]
		if err := putBack(p.Path, p.Before.Type, p.BackupPath, p.anchor); err != nil {
			return err
		}
	}
	if err := s.Catalog.RestoreSnapshot(before); err != nil {
		return err
	}
	return run.Finish()
}

func typeOf(info os.FileInfo) string {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return "link"
	case info.IsDir():
		return "dir"
	}
	return "file"
}
