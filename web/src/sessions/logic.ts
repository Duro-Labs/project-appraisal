import type { Decision, Group, Session } from '../api/types';
import { fmtTokens } from '../format';

export const label = (g: Group) => g.Name || g.Suggested || g.ID;
const has = (q: string, ...fields: string[]) => fields.some(f => f.toLowerCase().includes(q));
export const sessionHit = (s: Session, q: string) => Boolean(q) && has(q, s.Title, s.Cwd, s.Scope, s.Provider, s.ID);
export const groupHit = (g: Group, q: string) => !q || has(q, label(g), g.Scope) || g.Sessions.some(s => sessionHit(s, q));

export function visibleTree(groups: Group[], query: string): Array<{ group: Group; depth: number }> {
  const q = query.trim().toLowerCase();
  const byId = new Map(groups.map(g => [g.ID, g]));
  const rows: Array<{ group: Group; depth: number }> = [];
  const visible = (g: Group): boolean => groupHit(g, q) || g.Children.some(id => { const child = byId.get(id); return child ? visible(child) : false; });
  const walk = (g: Group, depth: number) => {
    if (!visible(g)) return;
    rows.push({ group: g, depth });
    g.Children.map(id => byId.get(id)).filter((child): child is Group => Boolean(child)).sort((a, b) => b.TreeTotal - a.TreeTotal).forEach(child => walk(child, depth + 1));
  };
  groups.filter(g => !g.ParentID).forEach(g => walk(g, 0));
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
