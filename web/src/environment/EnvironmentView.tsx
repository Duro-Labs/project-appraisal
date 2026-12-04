import { useEffect, useState } from 'react';
import type { CatalogItem, Source, Workspace, WorkspaceItem } from '../api/types';
import { useApi, type CatalogQuery } from '../api/client';
import { CatalogFilters } from './CatalogFilters';
import { ItemList } from './ItemList';
import { ItemPanel } from './ItemPanel';
import { WorkspaceList } from './WorkspaceList';
import type { Selection } from './state';

export function EnvironmentView() {
  const api = useApi();
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [sources, setSources] = useState<Source[]>([]);
  const [selection, setSelection] = useState<Selection>({ kind: 'catalog' });
  const [query, setQuery] = useState<CatalogQuery>({ kind: '', tool: '', origin: 0 });
  const [items, setItems] = useState<Array<WorkspaceItem | CatalogItem>>([]);
  const [selectedItem, setSelectedItem] = useState(0);
  const [error, setError] = useState('');
  useEffect(() => {
    let live = true;
    void Promise.all([api.workspaces(), api.sources()]).then(([ws, ss]) => { if (live) { setWorkspaces(ws); setSources(ss); setSelection(ws.length ? { kind: 'workspace', id: ws[0].ID } : { kind: 'catalog' }); } }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api]);
  useEffect(() => {
    let live = true;
    setItems([]); setSelectedItem(0); setError('');
    const pending = selection.kind === 'catalog' ? api.catalogItems(query) : api.workspaceItems(selection.id);
    void pending.then(rows => { if (live) setItems(rows); }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, selection, query]);
  return <div className="environment-layout"><WorkspaceList workspaces={workspaces} selected={selection} onSelect={setSelection} /><section className="environment-items">{selection.kind === 'catalog' && <CatalogFilters value={query} sources={sources} onChange={setQuery} />}{error && <p role="alert">{error}</p>}<ItemList rows={items} selectedId={selectedItem} onSelect={setSelectedItem} /></section><section className="environment-detail">{selectedItem ? <ItemPanel itemId={selectedItem} /> : <p className="muted">Pick an item.</p>}</section></div>;
}
