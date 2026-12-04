import type { Group } from '../api/types';
import { fmtTokens } from '../format';
import { label } from './logic';

export function GroupTree({ rows, selectedId, onSelect }: { rows: Array<{ group: Group; depth: number }>; selectedId: string; onSelect: (id: string) => void }) {
  if (!rows.length) return <p className="muted">No matching groups.</p>;
  return <div className="tree-list">{rows.map(({ group, depth }) => <button key={group.ID} className="tree-row" aria-current={selectedId === group.ID ? 'true' : undefined} style={{ paddingLeft: 16 + depth * 16 }} onClick={() => onSelect(group.ID)}>
    <span>{label(group)} <span className="muted">({group.Sessions.filter(s => !s.Child).length})</span></span><span className="muted">{fmtTokens(group.TreeTotal)}</span>
  </button>)}</div>;
}
