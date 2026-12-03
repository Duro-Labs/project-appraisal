import { useEffect, useState } from 'react';
import type { Decision, Group, SessionDetail } from '../api/types';
import { fmtTokens } from '../format';
import { label, sessionHit, splitDecisions } from './logic';

type Props = { group: Group; groups: Group[]; query: string; onDecide: (list: Decision[]) => void; onOpenSession: (id: string) => Promise<SessionDetail> };
export function GroupDetail({ group, groups, query, onDecide, onOpenSession }: Props) {
  const [name, setName] = useState(group.Name);
  const [target, setTarget] = useState('');
  const [selected, setSelected] = useState<string[]>([]);
  const [card, setCard] = useState<SessionDetail | null>(null);
  const [cardError, setCardError] = useState('');
  useEffect(() => { setName(group.Name); setSelected([]); setCard(null); setCardError(''); }, [group.ID, group.Name]);
  const others = groups.filter(other => other.ID !== group.ID && other.Roots.length).sort((a, b) => label(a).localeCompare(label(b)));
  const chosenTarget = target || others[0]?.Roots[0] || '';
  const anchor = group.Roots[0];
  const decision = (Kind: string, B = '', Name = '') => onDecide([{ Kind, A: anchor, B, Name }]);
  const split = (grouped: boolean) => { if (selected.length) onDecide(splitDecisions(group, selected, grouped)); };
  const open = async (id: string) => {
    setCardError('');
    try { setCard(await onOpenSession(id)); } catch (error) { setCard(null); setCardError(error instanceof Error ? error.message : String(error)); }
  };
  return <section className="group-detail">
    <h2>{label(group)}</h2>
    <p className="muted">{group.Scope} · {fmtTokens(group.Totals.Total)} tokens here, {fmtTokens(group.TreeTotal)} with nested groups · input {fmtTokens(group.Totals.Input)} · output {fmtTokens(group.Totals.Output)} · cache read {fmtTokens(group.Totals.CacheRead)} · cache write {fmtTokens(group.Totals.CacheWrite)}</p>
    <div className="control-row"><input aria-label="Group name" value={name} placeholder={group.Suggested} onChange={event => setName(event.target.value)} /><button onClick={() => decision('name', '', name)}>Rename</button></div>
    <div className="control-row"><select aria-label="Target group" value={chosenTarget} onChange={event => setTarget(event.target.value)}>{others.map(other => <option key={other.ID} value={other.Roots[0]}>{label(other)}</option>)}</select><button disabled={!chosenTarget} onClick={() => decision('merge', chosenTarget)}>Merge into</button><button disabled={!chosenTarget} onClick={() => decision('nest', chosenTarget)}>Nest under</button>{group.ParentID && <button onClick={() => decision('unnest')}>Unnest</button>}</div>
    <table><thead><tr><th></th><th>Session</th><th>Tool</th><th>Started</th><th>Tokens</th></tr></thead><tbody>{group.Sessions.map(s => <tr key={s.ID} className={sessionHit(s, query.trim().toLowerCase()) ? 'hit' : ''}><td>{!s.Child && <input type="checkbox" aria-label={`Select ${s.ID}`} checked={selected.includes(s.ID)} onChange={event => setSelected(current => event.target.checked ? [...current, s.ID] : current.filter(id => id !== s.ID))} />}</td><td>{s.Child && '↳ '}<button className="text-button" onClick={() => void open(s.ID)}>{s.Title || s.ID}</button></td><td>{s.Provider}</td><td>{s.Start.slice(0, 10)}</td><td className="numeric">{fmtTokens(s.Tokens)}</td></tr>)}</tbody></table>
    <div className="control-row"><button disabled={!selected.length} onClick={() => split(false)}>Detach selected</button><button disabled={!selected.length} onClick={() => split(true)}>Selected → new group</button></div>
    <h3>By model</h3><table><tbody>{Object.entries(group.Totals.ByModel).sort((a, b) => b[1] - a[1]).map(([model, tokens]) => <tr key={model}><td>{model}</td><td className="numeric">{fmtTokens(tokens)}</td></tr>)}</tbody></table>
    {cardError && <p role="alert">{cardError}</p>}{card && <section><h3>{card.Title || card.ID}</h3><pre>{card.Card}</pre></section>}
  </section>;
}
