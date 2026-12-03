import { useEffect, useState } from 'react';
import type { ActionRequest, CatalogItem, Source, Workspace, WorkspaceItem } from '../api/types';
import { useApi, type CatalogQuery } from '../api/client';
import { ActionDialog } from './ActionDialog';
import { request } from './actions';
import { BackupsView } from './BackupsView';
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
  const [reloads, setReloads] = useState(0);
  const [pending, setPending] = useState<ActionRequest | null>(null);
  useEffect(() => {
    let live = true;
    void Promise.all([api.workspaces(), api.sources()]).then(([ws, ss]) => { if (live) { setWorkspaces(ws); setSources(ss); setSelection(ws.length ? { kind: 'workspace', id: ws[0].ID } : { kind: 'catalog' }); } }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api]);
  useEffect(() => {
    if (reloads === 0) return;
    let live = true;
    void api.workspaces().then(ws => { if (live) setWorkspaces(ws); }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, reloads]);
  useEffect(() => {
    if (selection.kind === 'backups') return;
    let live = true;
    setError('');
    const pending = selection.kind === 'catalog' ? api.catalogItems(query) : api.workspaceItems(selection.id);
    void pending.then(rows => { if (live) setItems(rows); }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, selection, query, reloads]);
  const select = (next: Selection) => { setSelection(next); setItems([]); setSelectedItem(0); };
  const filter = (next: CatalogQuery) => { setQuery(next); setItems([]); setSelectedItem(0); };
  const changed = () => setReloads(n => n + 1);
  const workspace = selection.kind === 'workspace' ? workspaces.find(w => w.ID === selection.id) : undefined;
  const list = selection.kind === 'backups' ? <section className="environment-items backups-pane"><BackupsView /></section> : <>
    <section className="environment-items">
      {workspace && <header className="workspace-header"><h2>{workspace.Name}</h2>{workspace.TakenOver.skill && <p className="muted">Skills taken over {workspace.TakenOver.skill.slice(0, 10)}</p>}<button onClick={() => setPending(request('take_over', { WorkspaceID: workspace.ID }))}>Take over skills</button></header>}
      {selection.kind === 'catalog' && <CatalogFilters value={query} sources={sources} onChange={filter} />}{error && <p role="alert">{error}</p>}<ItemList rows={items} selectedId={selectedItem} onSelect={setSelectedItem} />
    </section>
    <section className="environment-detail">{selectedItem ? <ItemPanel itemId={selectedItem} workspaces={workspaces} onChanged={changed} /> : <p className="muted">Pick an item.</p>}</section>
  </>;
  return <div className="environment-layout"><WorkspaceList workspaces={workspaces} selected={selection} onSelect={select} />{list}
    {pending && <ActionDialog request={pending} onClose={applied => { setPending(null); if (applied) changed(); }} />}</div>;
}
