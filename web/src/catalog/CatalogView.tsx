import { useEffect, useState } from 'react';
import type { CatalogItem, Source, Workspace } from '../api/types';
import { useApi, type CatalogQuery } from '../api/client';
import { CatalogFilters } from '../environment/CatalogFilters';
import { ItemList } from '../environment/ItemList';
import { ItemPanel } from '../environment/ItemPanel';
import { sortByActivity, type ActivitySort } from '../environment/sort';

export function matches(item: CatalogItem, text: string): boolean {
  const needle = text.trim().toLowerCase();
  return !needle || [item.Name, item.Description, item.Key].some(field => field.toLowerCase().includes(needle));
}

export function CatalogView() {
  const api = useApi();
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [sources, setSources] = useState<Source[]>([]);
  const [query, setQuery] = useState<CatalogQuery>({ kind: '', tool: '', origin: 0 });
  const [search, setSearch] = useState('');
  const [sort, setSort] = useState<ActivitySort>('recent');
  const [items, setItems] = useState<CatalogItem[]>([]);
  const [selectedItem, setSelectedItem] = useState(0);
  const [error, setError] = useState('');
  const [reloads, setReloads] = useState(0);
  useEffect(() => {
    let live = true;
    void Promise.all([api.workspaces(), api.sources()]).then(([ws, ss]) => { if (live) { setWorkspaces(ws); setSources(ss); } }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, reloads]);
  useEffect(() => {
    let live = true;
    setError('');
    void api.catalogItems(query).then(rows => { if (live) setItems(rows); }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, query, reloads]);
  const shown = sortByActivity(items.filter(item => matches(item, search)), sort);
  const filter = (next: CatalogQuery) => { setQuery(next); setItems([]); setSelectedItem(0); };
  return <div className="catalog-layout">
    <section className="environment-items">
      <div className="catalog-filters"><label>Search<input type="search" value={search} onChange={event => setSearch(event.target.value)} placeholder="name, description or key" /></label><label>Sort items<select value={sort} onChange={event => setSort(event.target.value as ActivitySort)}><option value="recent">Recent activity</option><option value="name">Name</option></select></label></div>
      <CatalogFilters value={query} sources={sources} onChange={filter} />
      <p className="muted">{shown.length === items.length ? `${items.length} items` : `${shown.length} of ${items.length} items`}</p>
      {error && <p role="alert">{error}</p>}
      <ItemList rows={shown} selectedId={selectedItem} onSelect={setSelectedItem} />
    </section>
    <section className="environment-detail">{selectedItem ? <ItemPanel itemId={selectedItem} workspaces={workspaces} onChanged={() => setReloads(n => n + 1)} /> : <p className="muted">Pick an item.</p>}</section>
  </div>;
}
