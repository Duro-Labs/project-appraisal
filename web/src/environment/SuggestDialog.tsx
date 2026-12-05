import { useEffect, useRef, useState } from 'react';
import type { SuggestPick, Suggestions } from '../api/types';
import { useApi } from '../api/client';
import { request } from './actions';

function heading(p: SuggestPick) {
  if (p.Extra) return `Also available (${p.Group === 'core' ? 'any project' : p.Group})`;
  return p.Group === 'core' ? 'Core (any project)' : `Stack: ${p.Group}`;
}

export function SuggestDialog({ workspaceId, onClose }: { workspaceId: number; onClose: (applied: boolean) => void }) {
  const api = useApi();
  const [data, setData] = useState<Suggestions | null>(null);
  const [chosen, setChosen] = useState<Set<number>>(new Set());
  const [results, setResults] = useState<string[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const dialogRef = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = dialogRef.current;
    if (dialog?.showModal) dialog.showModal();
    else dialog?.setAttribute('open', '');
    return () => { if (dialog?.open && dialog.close) dialog.close(); };
  }, []);
  useEffect(() => {
    let live = true;
    void api.suggestions(workspaceId).then(s => {
      if (!live) return;
      setData(s);
      setChosen(new Set(s.Picks.filter(p => !p.Placed && !p.Extra).map(p => p.ItemID)));
    }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, workspaceId]);
  const toggle = (id: number) => setChosen(prev => { const next = new Set(prev); if (next.has(id)) next.delete(id); else next.add(id); return next; });
  const add = async () => {
    if (!data) return;
    setBusy(true);
    const lines: string[] = [];
    for (const p of data.Picks.filter(p => chosen.has(p.ItemID))) {
      try {
        const r = await api.action(request('add_to_project', { ItemID: p.ItemID, WorkspaceID: workspaceId, Tools: p.Tools }));
        lines.push(r.Refused ? `Kept ${p.Name}: ${r.Refused}` : `Added ${p.Name}`);
      } catch (e) { lines.push(`Failed ${p.Name}: ${String(e)}`); }
    }
    setResults(lines);
    setBusy(false);
  };
  let body;
  if (results) body = <><ul aria-label="Results">{results.map((l, i) => <li key={i}>{l}</li>)}</ul><button onClick={() => onClose(true)}>Close</button></>;
  else if (!data) body = error ? <><p role="alert">{error}</p><button onClick={() => onClose(false)}>Close</button></> : <p className="muted">Checking…</p>;
  else {
    const groups: Array<{ title: string; picks: SuggestPick[] }> = [];
    for (const p of data.Picks) {
      const title = heading(p);
      if (groups.at(-1)?.title !== title) groups.push({ title, picks: [] });
      groups.at(-1)!.picks.push(p);
    }
    body = <>
      <p className="muted">{data.Folder} · detected {data.Facts.join(' ') || 'nothing'}</p>
      {data.Untagged > 0 && <p className="muted">{data.Untagged} catalog items have no tags yet; <code>appraisal env suggest {data.Folder}</code> tags them with a model.</p>}
      {groups.length === 0 ? <p>Nothing in the catalog matches this project.</p> : groups.map(g => <fieldset key={g.title} className="suggest-group"><legend>{g.title}</legend>{g.picks.map(p => <label key={p.ItemID}>
        <input type="checkbox" disabled={p.Placed} checked={!p.Placed && chosen.has(p.ItemID)} onChange={() => toggle(p.ItemID)} />
        <strong>{p.Name}</strong> <span className="muted">{p.Kind}</span>{p.Placed && <span className="badge">placed</span>}{p.Description && <small>{p.Description}</small>}
      </label>)}</fieldset>)}
      <div className="dialog-buttons"><button disabled={busy || chosen.size === 0} onClick={() => void add()}>{`Add ${chosen.size} to project`}</button><button disabled={busy} onClick={() => onClose(false)}>Cancel</button></div>
    </>;
  }
  return <dialog ref={dialogRef} aria-modal="true" aria-label="Suggestions" className="action-dialog" onCancel={e => { e.preventDefault(); if (!busy) onClose(Boolean(results)); }}><h3>Suggestions</h3>{body}</dialog>;
}
