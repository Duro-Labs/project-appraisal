import { useState } from 'react';
import type { Workspace } from '../api/types';
import type { Selection } from './state';
import { sortByActivity, type ActivitySort } from './sort';

export function WorkspaceList({ workspaces, selected, onSelect }: { workspaces: Workspace[]; selected: Selection | null; onSelect: (s: Selection) => void }) {
  const [sort, setSort] = useState<ActivitySort>('recent');
  const rows = sortByActivity(workspaces, sort).sort((a, b) => Number(b.Global) - Number(a.Global));
  return <nav aria-label="Workspaces" className="workspace-list"><label className="sort-label">Sort workspaces<select value={sort} onChange={event => setSort(event.target.value as ActivitySort)}><option value="recent">Recent activity</option><option value="name">Name</option></select></label>{rows.map(w => <button key={w.ID} aria-current={selected?.kind === 'workspace' && selected.id === w.ID ? 'page' : undefined} onClick={() => onSelect({ kind: 'workspace', id: w.ID })}>{w.Name} <span className="muted">{Object.values(w.Counts).reduce((a, b) => a + b, 0)}</span></button>)}<button aria-current={selected?.kind === 'backups' ? 'page' : undefined} onClick={() => onSelect({ kind: 'backups' })}>Backups</button></nav>;
}
