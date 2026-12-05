import { useEffect, useState } from 'react';
import type { ActionRequest, Capability, Diff, Exclusion, ItemDetail, Placement, Workspace } from '../api/types';
import { useApi } from '../api/client';
import { shortSha } from '../format';
import { ActionDialog } from './ActionDialog';
import { request } from './actions';
import { DiffView } from './DiffView';
import { stateLabel } from './state';

export function ItemPanel({ itemId, workspaces, onChanged }: { itemId: number; workspaces: Workspace[]; onChanged: () => void }) {
  const api = useApi();
  const [detail, setDetail] = useState<ItemDetail | null>(null);
  const [error, setError] = useState('');
  const [left, setLeft] = useState(0);
  const [right, setRight] = useState(0);
  const [diff, setDiff] = useState<Diff | null>(null);
  const [opened, setOpened] = useState<{ path: string; text: string } | null>(null);
  const [pending, setPending] = useState<ActionRequest | null>(null);
  const [reloads, setReloads] = useState(0);
  useEffect(() => {
    let live = true;
    setDetail(null); setDiff(null); setOpened(null); setError('');
    void api.item(itemId).then(d => { if (live) { setDetail(d); setLeft(d.Versions[0]?.ID || 0); setRight(d.Versions[1]?.ID || 0); } }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, itemId, reloads]);
  const open = async (path: string, sha: string) => { try { setOpened({ path, text: await api.blobText(sha) }); setError(''); } catch (e) { setError(String(e)); } };
  const compare = async () => { try { setDiff(await api.diff(itemId, left, right)); setError(''); } catch (e) { setError(String(e)); } };
  const closeDialog = (applied: boolean) => {
    setPending(null);
    if (applied) { setReloads(n => n + 1); onChanged(); }
  };
  if (error && !detail) return <p role="alert">{error}</p>;
  if (!detail) return <p className="muted">Loading item…</p>;
  return <article className="item-panel"><h2>{detail.Item.Name}</h2>{detail.Item.Description && <p>{detail.Item.Description}</p>}<p className="muted">{detail.Item.Tools.join(' + ')}</p>{error && <p role="alert">{error}</p>}
    {pending && <ActionDialog request={pending} onClose={closeDialog} />}
    {['skill', 'hook', 'plugin', 'memory', 'rule'].includes(detail.Item.Kind)
      ? <SkillActions detail={detail} workspaces={workspaces} onAction={setPending} />
      : <p className="muted">Actions for {detail.Item.Kind}s arrive in a later phase.</p>}
    <ExclusionSection detail={detail} workspaces={workspaces} onAction={setPending} />
    <h3>Versions</h3>{detail.Versions.map(v => <section className="version" key={v.ID}><h4>{shortSha(v.Digest)} · {v.CreatedAt.slice(0, 10)}</h4>{v.Notes.map((note, i) => <p key={i}>{note}</p>)}<ul>{v.Origins.map((origin, i) => <li key={i}>{origin.SourceLabel} · {origin.Path}</li>)}</ul><ul>{v.Files.map(file => <li key={file.Path}><button className="text-button" disabled={file.Absent || Boolean(file.Link) || !file.SHA} onClick={() => void open(file.Path, file.SHA)}>{file.Path}</button> <span className="muted">{file.Mode.toString(8)}{file.Link && ` · link → ${file.Link}`}{file.Absent && ' · content not stored'}{file.Redacted.length > 0 && ` · redacted: ${file.Redacted.join(', ')}`}</span></li>)}</ul></section>)}
    {opened && <section><h4>{opened.path}</h4><pre>{opened.text}</pre></section>}
    {detail.Versions.length >= 2 && <section className="compare"><h3>Compare versions</h3><label>Left<select value={left} onChange={e => setLeft(Number(e.target.value))}>{detail.Versions.map(v => <option key={v.ID} value={v.ID}>{shortSha(v.Digest)}</option>)}</select></label><label>Right<select value={right} onChange={e => setRight(Number(e.target.value))}>{detail.Versions.map(v => <option key={v.ID} value={v.ID}>{shortSha(v.Digest)}</option>)}</select></label><button disabled={!left || !right || left === right} onClick={() => void compare()}>Compare</button>{diff && <DiffView diff={diff} />}</section>}
    <h3>Found in</h3><ul>{detail.FoundIn.map((found, i) => <li key={i}>{found.Workspace} · {found.State} · {found.Paths.join(', ')}</li>)}</ul>
    {detail.Bindings.length > 0 && <><h3>Runs on</h3><ul>{detail.Bindings.map((binding, i) => <li key={i}>{binding.Tool} · {binding.Event} · {binding.Matcher} · {binding.Config}</li>)}</ul></>}
  </article>;
}

const sourceStates: Record<string, string> = { newer: 'newer than the catalog', same: 'matches the catalog', missing: 'missing', older: 'matches an earlier catalog version' };

function SkillActions({ detail, workspaces, onAction }: { detail: ItemDetail; workspaces: Workspace[]; onAction: (r: ActionRequest) => void }) {
  const projects = workspaces.filter(w => !w.Global);
  const [tools, setTools] = useState<string[]>(detail.Item.Tools);
  const [project, setProject] = useState(projects[0]?.ID || 0);
  const ItemID = detail.Item.ID;
  const toggle = (tool: string, on: boolean) => setTools(current => detail.Item.Tools.filter(t => t === tool ? on : current.includes(t)));
  const [source, setSource] = useState(detail.Source);
  useEffect(() => setSource(detail.Source), [ItemID, detail.Source]);
  const unsupported = (detail.Capabilities ?? []).filter(c => c.Op === 'activate' && c.Scope === 'global' && !c.Supported && !detail.Item.Tools.includes(c.Tool) && detail.Item.Kind === 'plugin');
  const memory = detail.Item.Kind === 'memory';
  const projectable = ['skill', 'plugin', 'rule'].includes(detail.Item.Kind) || memory;
  return <>
    {!memory && detail.Item.Kind !== 'plugin' && <section className="edit-location"><label>{detail.Item.Kind === 'hook' ? 'Edit location (script)' : detail.Item.Kind === 'rule' ? 'Edit location (file or file#section)' : 'Edit location'}<input type="text" value={source} onChange={e => setSource(e.target.value)} /></label>
      <button onClick={() => onAction(request('set_source', { ItemID, Path: source }))}>Set edit location</button>
      {detail.Source && <button onClick={() => onAction(request('set_source', { ItemID, Path: '' }))}>Clear</button>}
      {detail.Source && (detail.SourceState === 'unreadable'
        ? <p role="alert">Edit location unreadable: {detail.SourceError}</p>
        : <p className="muted">Edit location: {sourceStates[detail.SourceState] ?? detail.SourceState}</p>)}
    </section>}
    {detail.Placements.length > 0 && <><h3>Placements</h3>{detail.Placements.map(p => <PlacementView key={p.ID} placement={p} detail={detail} global={workspaces.find(w => w.ID === p.WorkspaceID)?.Global ?? false} onAction={onAction} />)}</>}
    <section className="activate"><h3>Activate</h3>
      {!memory && <><fieldset><legend>Tools</legend>{detail.Item.Tools.map(tool => <label key={tool}><input type="checkbox" checked={tools.includes(tool)} onChange={e => toggle(tool, e.target.checked)} />{tool}</label>)}
        {unsupported.map(c => <Unsupported key={c.Tool} cell={c} />)}</fieldset>
      <button disabled={tools.length === 0} onClick={() => onAction(request('make_global', { ItemID, Tools: tools }))}>Make global</button></>}
      {projectable && <><label>Project<select value={project} onChange={e => setProject(Number(e.target.value))}>{projects.map(w => <option key={w.ID} value={w.ID}>{w.Name}</option>)}</select></label>
      <button disabled={tools.length === 0 || !project} onClick={() => onAction(request('add_to_project', { ItemID, WorkspaceID: project, Tools: tools }))}>Add to project</button></>}
    </section>
  </>;
}

function PlacementView({ placement: p, detail, global, onAction }: { placement: Placement; detail: ItemDetail; global: boolean; onAction: (r: ActionRequest) => void }) {
  const [version, setVersion] = useState(p.VersionID);
  const at = { ItemID: detail.Item.ID, WorkspaceID: p.WorkspaceID };
  const digest = detail.Versions.find(v => v.ID === p.VersionID)?.Digest ?? '';
  return <section aria-label={`Placement in ${p.Workspace}`} className="placement"><h4>{p.Workspace} · {stateLabel(p)} · {shortSha(digest)}</h4>
    <p className="muted">{p.Tools.join(' + ')}</p>
    <ul>{p.Paths.map(path => <li key={path}>{path}</li>)}{p.Drift.map((d, i) => <li key={`${d.Path}:${i}`}>Drift: {d.Status}{d.Detail && ` · ${d.Detail}`} {d.Path}</li>)}</ul>
    {!p.Follow && <span className="badge">pinned</span>}
    {p.Behind && <button onClick={() => onAction(request('update_from_source', at))}>Update from source</button>}
    {!p.Follow && <button onClick={() => onAction(request('follow_source', at))}>Follow source</button>}
    {(p.State === 'active' || p.State === 'drift') && <button onClick={() => onAction(request('deactivate', at))}>Deactivate</button>}
    {p.State === 'inactive' && <button onClick={() => onAction(global ? request('make_global', { ItemID: at.ItemID, Tools: p.Tools }) : request('add_to_project', { ...at, Tools: p.Tools }))}>Activate</button>}
    {p.Drift.length > 0 && <><button onClick={() => onAction(request('adopt_drift', at))}>Adopt drift</button><button onClick={() => onAction(request('revert_drift', at))}>Revert drift</button></>}
    {(detail.Item.Kind === 'skill' || detail.Item.Kind === 'memory') && detail.Versions.length >= 2 && <><label>Version<select value={version} onChange={e => setVersion(Number(e.target.value))}>{detail.Versions.map(v => <option key={v.ID} value={v.ID}>{shortSha(v.Digest)}</option>)}</select></label><button disabled={version === p.VersionID} onClick={() => onAction(request('choose_version', { ...at, VersionID: version }))}>Use version</button></>}
  </section>;
}

function Unsupported({ cell }: { cell: Capability }) {
  return <span className="unsupported"><label><input type="checkbox" disabled />{cell.Tool}</label> <span className="muted">({cell.Reason})</span></span>;
}

function ExclusionSection({ detail, workspaces, onAction }: { detail: ItemDetail; workspaces: Workspace[]; onAction: (r: ActionRequest) => void }) {
  const exclusions = detail.Exclusions ?? [];
  const projects = workspaces.filter(w => !w.Global && !exclusions.some(x => x.WorkspaceID === w.ID && x.State !== 'inactive'));
  const cells = (detail.Capabilities ?? []).filter(c => c.Op === 'exclude' && c.Scope === 'project' && c.Kind === detail.Item.Kind);
  const globalActive = detail.Placements.some(p => workspaces.find(w => w.ID === p.WorkspaceID)?.Global && (p.State === 'active' || p.State === 'drift'));
  const [project, setProject] = useState(projects[0]?.ID || 0);
  useEffect(() => { if (!projects.some(w => w.ID === project)) setProject(projects[0]?.ID || 0); }, [projects, project]);
  const [tools, setTools] = useState<string[]>(cells.filter(c => c.Supported).map(c => c.Tool));
  const ItemID = detail.Item.ID;
  if (!globalActive && exclusions.length === 0) return null;
  const toggle = (tool: string, on: boolean) => setTools(current => on ? [...current, tool] : current.filter(t => t !== tool));
  return <section className="exclude"><h3>Exclude from project</h3>
    {exclusions.map(x => <ExclusionView key={x.WorkspaceID} exclusion={x} itemId={ItemID} onAction={onAction} />)}
    {globalActive && projects.length > 0 && <>
      <fieldset><legend>Exclude for</legend>{cells.map(c => c.Supported
        ? <label key={c.Tool}><input type="checkbox" checked={tools.includes(c.Tool)} onChange={e => toggle(c.Tool, e.target.checked)} />{c.Tool}</label>
        : <Unsupported key={c.Tool} cell={c} />)}</fieldset>
      <label>Exclude from<select value={project} onChange={e => setProject(Number(e.target.value))}>{projects.map(w => <option key={w.ID} value={w.ID}>{w.Name}</option>)}</select></label>
      <button disabled={tools.length === 0 || !project} onClick={() => onAction(request('exclude', { ItemID, WorkspaceID: project, Tools: tools }))}>Exclude from project</button>
    </>}
  </section>;
}

function ExclusionView({ exclusion: x, itemId, onAction }: { exclusion: Exclusion; itemId: number; onAction: (r: ActionRequest) => void }) {
  const at = { ItemID: itemId, WorkspaceID: x.WorkspaceID, Kind: 'exclusion' };
  const live = x.State === 'active' || x.State === 'drift';
  return <section aria-label={`Exclusion in ${x.Workspace}`} className="placement"><h4>{x.Workspace} · {x.State === 'active' ? 'excluded' : x.State}</h4>
    <p className="muted">{x.Tools.join(' + ')}</p>
    <ul>{x.Paths.map(path => <li key={path}>{path}</li>)}{x.Drift.map((d, i) => <li key={`${d.Path}:${i}`}>Drift: {d.Status}{d.Detail && ` · ${d.Detail}`} {d.Path}</li>)}</ul>
    {live && <button onClick={() => onAction(request('unexclude', { ItemID: itemId, WorkspaceID: x.WorkspaceID }))}>Undo exclusion</button>}
    {!live && <button onClick={() => onAction(request('exclude', { ItemID: itemId, WorkspaceID: x.WorkspaceID, Tools: x.Tools }))}>Exclude again</button>}
    {x.Drift.length > 0 && <><button onClick={() => onAction(request('adopt_drift', at))}>Adopt drift</button><button onClick={() => onAction(request('revert_drift', at))}>Revert drift</button></>}
  </section>;
}
