import { useEffect, useState } from 'react';
import type { Diff, ItemDetail } from '../api/types';
import { useApi } from '../api/client';
import { shortSha } from '../format';
import { DiffView } from './DiffView';

export function ItemPanel({ itemId }: { itemId: number }) {
  const api = useApi();
  const [detail, setDetail] = useState<ItemDetail | null>(null);
  const [error, setError] = useState('');
  const [left, setLeft] = useState(0);
  const [right, setRight] = useState(0);
  const [diff, setDiff] = useState<Diff | null>(null);
  const [opened, setOpened] = useState<{ path: string; text: string } | null>(null);
  useEffect(() => {
    let live = true;
    setDetail(null); setDiff(null); setOpened(null); setError('');
    void api.item(itemId).then(d => { if (live) { setDetail(d); setLeft(d.Versions[0]?.ID || 0); setRight(d.Versions[1]?.ID || 0); } }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, itemId]);
  const open = async (path: string, sha: string) => { try { setOpened({ path, text: await api.blobText(sha) }); setError(''); } catch (e) { setError(String(e)); } };
  const compare = async () => { try { setDiff(await api.diff(itemId, left, right)); setError(''); } catch (e) { setError(String(e)); } };
  if (error && !detail) return <p role="alert">{error}</p>;
  if (!detail) return <p className="muted">Loading item…</p>;
  return <article className="item-panel"><h2>{detail.Item.Name}</h2>{detail.Item.Description && <p>{detail.Item.Description}</p>}<p className="muted">{detail.Item.Tools.join(' + ')}</p>{error && <p role="alert">{error}</p>}
    <h3>Versions</h3>{detail.Versions.map(v => <section className="version" key={v.ID}><h4>{shortSha(v.Digest)} · {v.CreatedAt.slice(0, 10)}</h4>{v.Notes.map((note, i) => <p key={i}>{note}</p>)}<ul>{v.Origins.map((origin, i) => <li key={i}>{origin.SourceLabel} · {origin.Path}</li>)}</ul><ul>{v.Files.map(file => <li key={file.Path}><button className="text-button" disabled={file.Absent || Boolean(file.Link) || !file.SHA} onClick={() => void open(file.Path, file.SHA)}>{file.Path}</button> <span className="muted">{file.Mode.toString(8)}{file.Link && ` · link → ${file.Link}`}{file.Absent && ' · content not stored'}{file.Redacted.length > 0 && ` · redacted: ${file.Redacted.join(', ')}`}</span></li>)}</ul></section>)}
    {opened && <section><h4>{opened.path}</h4><pre>{opened.text}</pre></section>}
    {detail.Versions.length >= 2 && <section className="compare"><h3>Compare versions</h3><label>Left<select value={left} onChange={e => setLeft(Number(e.target.value))}>{detail.Versions.map(v => <option key={v.ID} value={v.ID}>{shortSha(v.Digest)}</option>)}</select></label><label>Right<select value={right} onChange={e => setRight(Number(e.target.value))}>{detail.Versions.map(v => <option key={v.ID} value={v.ID}>{shortSha(v.Digest)}</option>)}</select></label><button disabled={!left || !right || left === right} onClick={() => void compare()}>Compare</button>{diff && <DiffView diff={diff} />}</section>}
    <h3>Found in</h3><ul>{detail.FoundIn.map((found, i) => <li key={i}>{found.Workspace} · {found.State} · {found.Paths.join(', ')}</li>)}</ul>
    {detail.Bindings.length > 0 && <><h3>Runs on</h3><ul>{detail.Bindings.map((binding, i) => <li key={i}>{binding.Tool} · {binding.Event} · {binding.Matcher} · {binding.Config}</li>)}</ul></>}
  </article>;
}
