package api

import "time"

type Session struct {
	ID, Provider, Title, Scope, Cwd string
	Start                           time.Time
	Tokens                          int64
	Child                           bool
}

type Totals struct {
	Input, Output, CacheRead, CacheWrite, Reasoning, Calls, Total int64
	ByModel, ByProvider                                           map[string]int64
}

type Group struct {
	ID, Name, Suggested, ParentID, Scope string
	Roots, Children                      []string
	Totals                               Totals
	TreeTotal                            int64
	Start, End                           time.Time
	Sessions                             []Session
}

type Groups struct {
	Groups []Group `json:"groups"`
	Stale  int     `json:"stale"`
}

type Usage struct {
	Model, BillingProvider                                 string
	Input, Output, CacheRead, CacheWrite, Reasoning, Calls int64
}

type SessionDetail struct {
	ID, Provider, Title, Cwd, Branch string
	Start, End                       time.Time
	Usage                            []Usage
	Card                             string
}

type Decision struct{ Kind, A, B, Name string }

type Workspace struct {
	ID                int64
	Key, Name, Remote string
	Global            bool
	Paths             []string
	Counts            map[string]int
	TakenOver         map[string]time.Time
	LastSessionAt     time.Time
}

type WorkspaceItem struct {
	ItemID                  int64
	Kind, Name, Description string
	Tools                   []string
	State, Reason, Builtin  string
	Paths                   []string
	PlacementID, VersionID  int64
	Exclusion               *Exclusion
}

type Exclusion struct {
	WorkspaceID      int64
	Workspace, State string
	Tools, Paths     []string
	Drift            []DriftFile
}

type CatalogItem struct {
	ID                           int64
	Key, Kind, Name, Description string
	Tools                        []string
	Versions                     int
	Origins                      []string
	Source, SourceState          string
	SourceError                  string
	Placements                   []PlacementSummary
	LastSessionAt                time.Time
}

type PlacementSummary struct {
	WorkspaceID    int64
	Workspace      string
	State          string
	Follow, Behind bool
}

type Source struct {
	ID                            int64
	Kind, Label, Host, User, Path string
	UpdatedAt                     time.Time
	Counts                        map[string]int
}

type VersionFile struct {
	Path     string
	Mode     uint32
	SHA      string
	Size     int64
	Link     string
	Redacted []string
	Absent   bool
}

type Origin struct {
	SourceID                                 int64
	SourceKind, SourceLabel, Path, Workspace string
}

type Version struct {
	ID        int64
	Digest    string
	CreatedAt time.Time
	Notes     []string
	Files     []VersionFile
	Origins   []Origin
}

type FoundIn struct {
	WorkspaceID      int64
	Workspace, State string
	Paths            []string
}

type HookBinding struct{ Tool, Workspace, Config, Event, Matcher, Entry, SourceLabel string }

type ItemDetail struct {
	Item                CatalogItem
	Versions            []Version
	FoundIn             []FoundIn
	Bindings            []HookBinding
	Placements          []Placement
	Source, SourceState string
	SourceError         string
	SourceVersionID     int64
	Capabilities        []Capability
	Exclusions          []Exclusion
}

type Capability struct {
	Tool, Kind, Scope, Op string
	Supported             bool
	Setting, Reason       string
}

type DiffRow struct {
	Op                  string
	Left, Right         string
	LeftLine, RightLine int
}

type FileDiff struct {
	Path, Status, Note string
	Binary             bool
	Rows               []DiffRow
}

type Diff struct {
	A, B  int64
	Files []FileDiff
}

const (
	ActionMakeGlobal       = "make_global"
	ActionAddToProject     = "add_to_project"
	ActionDeactivate       = "deactivate"
	ActionChooseVersion    = "choose_version"
	ActionAdoptDrift       = "adopt_drift"
	ActionRevertDrift      = "revert_drift"
	ActionTakeOver         = "take_over"
	ActionRestoreBackup    = "restore_backup"
	ActionSetSource        = "set_source"
	ActionFollowSource     = "follow_source"
	ActionUpdateFromSource = "update_from_source"
	ActionExclude          = "exclude"
	ActionUnexclude        = "unexclude"
)

type ActionRequest struct {
	Action                         string
	DryRun                         bool
	ItemID, WorkspaceID, VersionID int64
	Tools                          []string
	Path, Kind, Run                string
	Expect                         string
}

type Change struct{ Op, Path, Detail string }

type ActionResult struct {
	Action, Refused, Run, BackupDir string
	Digest                          string
	DryRun                          bool
	Changes                         []Change
	Warnings, Backups, Commands     []string
}

type DriftFile struct{ Path, Status, Detail string }

type Placement struct {
	ID, WorkspaceID, VersionID int64
	Workspace, State           string
	Tools, Locations, Paths    []string
	Drift                      []DriftFile
	Follow, Behind             bool
}

type BackupPath struct{ Path, Before, After string }

type BackupRun struct {
	Run, Action, Dir, RestoredBy string
	CreatedAt                    time.Time
	Finished                     bool
	Paths                        []BackupPath
}

type Suggestions struct {
	Folder   string
	Facts    []string
	Untagged int
	Picks    []SuggestPick
}

type SuggestPick struct {
	ItemID                         int64
	Kind, Name, Description, Group string
	Tools                          []string
	Extra, Placed                  bool
}
