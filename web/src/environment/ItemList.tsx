import type { CatalogItem, WorkspaceItem } from '../api/types';
import { groupByKind, stateLabel } from './state';

function isWorkspace(row: WorkspaceItem | CatalogItem): row is WorkspaceItem { return 'State' in row; }
const plural: Record<string, string> = { skill: 'Skills', rule: 'Rules', memory: 'Memories', hook: 'Hooks', plugin: 'Plugins' };
function placed(row: CatalogItem) {
  const names = row.Placements.filter(p => p.State === 'active').map(p => p.Workspace);
  return names.length ? names.join(' · ') : 'not placed';
}
export function ItemList({ rows, selectedId, onSelect }: { rows: Array<WorkspaceItem | CatalogItem>; selectedId?: number; onSelect: (id: number) => void }) {
  if (!rows.length) return <p className="muted">No items found.</p>;
  return <div className="item-list">{groupByKind(rows).map(group => <section key={group.kind}><h2>{plural[group.kind] || group.kind} ({group.rows.length})</h2>{group.rows.map(row => {
    const id = isWorkspace(row) ? row.ItemID : row.ID;
    return <button key={`${group.kind}:${row.Name}:${id}`} disabled={!id} aria-current={selectedId === id ? 'true' : undefined} onClick={() => onSelect(id)}><strong>{row.Name}</strong>{row.Tools.length > 0 && <span>{row.Tools.join(' + ')}</span>}{isWorkspace(row) ? <><span className="badge">{stateLabel(row)}</span>{row.State === 'not_ingested' && row.Reason && <small>{row.Reason}</small>}</> : <><span className="muted">{row.Versions} versions</span><span className="muted">{placed(row)}</span>{row.SourceState === 'newer' && <span className="badge">newer in source</span>}{row.SourceState === 'older' && <span className="badge">older in source</span>}{row.SourceState === 'missing' && <span className="badge">source missing</span>}{row.SourceState === 'unreadable' && <span className="badge" title={row.SourceError}>unreadable</span>}{row.Placements.some(p => !p.Follow) && <span className="badge">pinned</span>}{row.Origins.length > 0 && <small>{row.Origins.join(' · ')}</small>}</>}</button>;
  })}</section>)}</div>;
}
