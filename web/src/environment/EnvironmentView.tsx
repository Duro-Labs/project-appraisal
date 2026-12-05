import { useEffect, useState } from 'react';
import type { ActionRequest, Workspace, WorkspaceItem } from '../api/types';
import { useApi } from '../api/client';
import { ActionDialog } from './ActionDialog';
import { request } from './actions';
import { SuggestDialog } from './SuggestDialog';
import { BackupsView } from './BackupsView';
import { ItemList } from './ItemList';
import { ItemPanel } from './ItemPanel';
import { WorkspaceList } from './WorkspaceList';
import type { Selection } from './state';

export function EnvironmentView() {
  const api = useApi();
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [selection, setSelection] = useState<Selection | null>(null);
  const [items, setItems] = useState<WorkspaceItem[]>([]);
  const [selectedItem, setSelectedItem] = useState(0);
  const [error, setError] = useState('');
  const [reloads, setReloads] = useState(0);
  const [pending, setPending] = useState<ActionRequest | null>(null);
  const [suggesting, setSuggesting] = useState(0);
  useEffect(() => {
    let live = true;
    void api.workspaces().then(ws => { if (live) { setWorkspaces(ws); setSelection(ws.length ? { kind: 'workspace', id: ws[0].ID } : null); } }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api]);
  useEffect(() => {
    if (reloads === 0) return;
    let live = true;
    void api.workspaces().then(ws => { if (live) setWorkspaces(ws); }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, reloads]);
  useEffect(() => {
    if (!selection || selection.kind === 'backups') return;
    let live = true;
    setError('');
    void api.workspaceItems(selection.id).then(rows => { if (live) setItems(rows); }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, selection, reloads]);
  const select = (next: Selection) => { setSelection(next); setItems([]); setSelectedItem(0); };
  const changed = () => setReloads(n => n + 1);
  const workspace = selection?.kind === 'workspace' ? workspaces.find(w => w.ID === selection.id) : undefined;
  const list = selection?.kind === 'backups' ? <section className="environment-items backups-pane"><BackupsView /></section> : <>
    <section className="environment-items">
      {workspace && <header className="workspace-header"><h2>{workspace.Name}</h2>{workspace.TakenOver.skill && <p className="muted">Skills taken over {workspace.TakenOver.skill.slice(0, 10)}</p>}{workspace.TakenOver.hook && <p className="muted">Hooks taken over {workspace.TakenOver.hook.slice(0, 10)}</p>}{workspace.TakenOver.plugin && <p className="muted">Plugins taken over {workspace.TakenOver.plugin.slice(0, 10)}</p>}{workspace.TakenOver.memory && <p className="muted">Memories taken over {workspace.TakenOver.memory.slice(0, 10)}</p>}{workspace.TakenOver.rule && <p className="muted">Rules taken over {workspace.TakenOver.rule.slice(0, 10)}</p>}<button onClick={() => setPending(request('take_over', { WorkspaceID: workspace.ID, Kind: 'skill' }))}>Take over skills</button>{workspace.Global && <button onClick={() => setPending(request('take_over', { WorkspaceID: workspace.ID, Kind: 'hook' }))}>Take over hooks</button>}{workspace.Global && <button onClick={() => setPending(request('take_over', { WorkspaceID: workspace.ID, Kind: 'plugin' }))}>Take over plugins</button>}{workspace.Global && <button onClick={() => setPending(request('take_over', { WorkspaceID: workspace.ID, Kind: 'rule' }))}>Take over rules</button>}{!workspace.Global && <button onClick={() => setPending(request('take_over', { WorkspaceID: workspace.ID, Kind: 'memory' }))}>Take over memories</button>}{!workspace.Global && <button onClick={() => setSuggesting(workspace.ID)}>Suggest</button>}</header>}
      {!selection && !error && <p className="muted">No workspaces yet. Run a catalog scan.</p>}{error && <p role="alert">{error}</p>}<ItemList rows={items} selectedId={selectedItem} onSelect={setSelectedItem} />
    </section>
    <section className="environment-detail">{selectedItem ? <ItemPanel itemId={selectedItem} workspaces={workspaces} onChanged={changed} /> : <p className="muted">Pick an item.</p>}</section>
  </>;
  return <div className="environment-layout"><WorkspaceList workspaces={workspaces} selected={selection} onSelect={select} />{list}
    {pending && <ActionDialog request={pending} onClose={applied => { setPending(null); if (applied) changed(); }} />}
    {suggesting > 0 && <SuggestDialog workspaceId={suggesting} onClose={applied => { setSuggesting(0); if (applied) changed(); }} />}</div>;
}
