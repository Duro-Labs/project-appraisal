import type { Source } from '../api/types';
import type { CatalogQuery } from '../api/client';

export function CatalogFilters({ value, sources, onChange }: { value: CatalogQuery; sources: Source[]; onChange: (query: CatalogQuery) => void }) {
  return <div className="catalog-filters"><label>Kind<select value={value.kind} onChange={event => onChange({ ...value, kind: event.target.value })}><option value="">All</option>{['skill', 'rule', 'memory', 'hook', 'plugin'].map(k => <option key={k} value={k}>{k}</option>)}</select></label><label>Tool<select value={value.tool} onChange={event => onChange({ ...value, tool: event.target.value })}><option value="">All</option>{['Claude', 'Codex', 'Cursor', 'Hermes'].map(t => <option key={t} value={t}>{t}</option>)}</select></label><label>Origin<select value={value.origin} onChange={event => onChange({ ...value, origin: Number(event.target.value) })}><option value={0}>All</option>{sources.map(source => <option key={source.ID} value={source.ID}>{source.Label}</option>)}</select></label></div>;
}
