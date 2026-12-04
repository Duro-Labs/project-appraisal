import type { Workspace } from '../api/types';
import type { Selection } from './state';

export function WorkspaceList({ workspaces, selected, onSelect }: { workspaces: Workspace[]; selected: Selection; onSelect: (s: Selection) => void }) {
  return <nav aria-label="Workspaces" className="workspace-list"><button aria-current={selected.kind === 'catalog' ? 'page' : undefined} onClick={() => onSelect({ kind: 'catalog' })}>Catalog</button>{workspaces.map(w => <button key={w.ID} aria-current={selected.kind === 'workspace' && selected.id === w.ID ? 'page' : undefined} onClick={() => onSelect({ kind: 'workspace', id: w.ID })}>{w.Name} <span className="muted">{Object.values(w.Counts).reduce((a, b) => a + b, 0)}</span></button>)}<button aria-current={selected.kind === 'backups' ? 'page' : undefined} onClick={() => onSelect({ kind: 'backups' })}>Backups</button></nav>;
}
