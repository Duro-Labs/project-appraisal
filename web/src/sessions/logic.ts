import type { Decision, Group, Session } from '../api/types';
import { fmtTokens } from '../format';

export const label = (g: Group) => g.Name || g.Suggested || g.ID;
const has = (q: string, ...fields: string[]) => fields.some(f => f.toLowerCase().includes(q));
export const sessionHit = (s: Session, q: string) => Boolean(q) && has(q, s.Title, s.Cwd, s.Scope, s.Provider, s.ID);
export const groupHit = (g: Group, q: string) => !q || has(q, label(g), g.Scope) || g.Sessions.some(s => sessionHit(s, q));

export type GroupSort = 'recent' | 'tokens';

export function visibleTree(groups: Group[], query: string, sort: GroupSort = 'recent'): Array<{ group: Group; depth: number }> {
  const q = query.trim().toLowerCase();
  const byId = new Map(groups.map(g => [g.ID, g]));
  const rows: Array<{ group: Group; depth: number }> = [];
  const latest = new Map<string, number>();
  const visiting = new Set<string>();
  const time = (value: string) => { const n = Date.parse(value); return Number.isNaN(n) ? 0 : n; };
  const latestInTree = (g: Group): number => {
    if (latest.has(g.ID)) return latest.get(g.ID)!;
    if (visiting.has(g.ID)) return 0;
    visiting.add(g.ID);
    const at = Math.max(time(g.Start), time(g.End), ...g.Children.map(id => byId.get(id)).filter((child): child is Group => Boolean(child)).map(latestInTree));
    visiting.delete(g.ID);
    latest.set(g.ID, at);
    return at;
  };
  const compare = (a: Group, b: Group) => (sort === 'recent' ? latestInTree(b) - latestInTree(a) : 0) || b.TreeTotal - a.TreeTotal || a.ID.localeCompare(b.ID);
  const visible = (g: Group): boolean => groupHit(g, q) || g.Children.some(id => { const child = byId.get(id); return child ? visible(child) : false; });
  const walk = (g: Group, depth: number) => {
    if (!visible(g)) return;
    rows.push({ group: g, depth });
    g.Children.map(id => byId.get(id)).filter((child): child is Group => Boolean(child)).sort(compare).forEach(child => walk(child, depth + 1));
  };
  groups.filter(g => !g.ParentID).sort(compare).forEach(g => walk(g, 0));
  return rows;
}

export function summary(groups: Group[], query: string, stale: number): string {
  const q = query.trim().toLowerCase();
  if (q) {
    const hits = groups.filter(g => groupHit(g, q));
    return `${hits.length} of ${groups.length} groups match · ${fmtTokens(hits.reduce((n, g) => n + g.Totals.Total, 0))} tokens`;
  }
  const total = groups.filter(g => !g.ParentID).reduce((n, g) => n + g.TreeTotal, 0);
  return `${groups.length} groups · ${fmtTokens(total)} tokens${stale ? ` · ${stale} stale decisions` : ''}`;
}

export function splitDecisions(g: Group, selected: string[], grouped: boolean): Decision[] {
  const rest = g.Sessions.filter(s => !s.Child && !selected.includes(s.ID)).map(s => s.ID);
  return [
    ...rest.slice(1).map(id => ({ Kind: 'merge', A: rest[0], B: id, Name: '' })),
    ...selected.map(id => ({ Kind: 'detach', A: id, B: '', Name: '' })),
    ...(grouped ? selected.slice(1).map(id => ({ Kind: 'merge', A: selected[0], B: id, Name: '' })) : []),
  ];
}
