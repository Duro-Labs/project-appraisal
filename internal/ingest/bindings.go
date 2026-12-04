package ingest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func (l *local) bindings(listed []scan.Item) error {
	var out []catalog.HookBinding
	for _, item := range listed {
		if item.Kind != "hook" || scan.HookFile(item.Name) || !slices.Contains(covered, item.Provider) {
			continue
		}
		body, err := os.ReadFile(item.Path)
		if err != nil {
			continue
		}
		ws := l.global
		if !item.Global {
			dir := strings.TrimSuffix(item.Scope, " config")
			ws, err = l.workspace(dir, filepath.Join(dir, "_"))
			if err != nil {
				continue
			}
		}
		for _, entry := range scan.HookEntries(item.Provider, item.Path, body) {
			if len(entry.Scripts) == 0 {
				l.report.InlineHooks++
			}
			for _, script := range entry.Scripts {
				id, ok := l.scripts[script]
				if !ok {
					l.report.InlineHooks++
					continue
				}
				out = append(out, catalog.HookBinding{ItemID: id, Tool: item.Provider, Workspace: ws.key, Config: item.Path,
					Event: entry.Event, Matcher: entry.Matcher, Entry: string(entry.Entry)})
			}
		}
	}
	return l.c.ReplaceHookBindings(l.src, out)
}
