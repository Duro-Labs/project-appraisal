import { useEffect, useMemo, useState } from 'react';
import type { Decision, Groups } from '../api/types';
import { useApi } from '../api/client';
import { GroupDetail } from './GroupDetail';
import { GroupTree } from './GroupTree';
import { summary, visibleTree, type GroupSort } from './logic';

export function SessionsView() {
  const api = useApi();
  const [data, setData] = useState<Groups>({ groups: [], stale: 0 });
  const [query, setQuery] = useState('');
  const [sort, setSort] = useState<GroupSort>('recent');
  const [selectedId, setSelectedId] = useState('');
  const [error, setError] = useState('');
  useEffect(() => { let live = true; void api.groups().then(groups => { if (live) setData(groups); }).catch(err => { if (live) setError(String(err)); }); return () => { live = false; }; }, [api]);
  const rows = useMemo(() => visibleTree(data.groups, query, sort), [data.groups, query, sort]);
  const selected = data.groups.find(group => group.ID === selectedId);
  const decide = async (list: Decision[]) => {
    setError('');
    try { setData(await api.decide(list)); } catch (err) { setError(String(err)); }
  };
  return <div className="sessions-layout">
    <aside className="sessions-sidebar"><label className="search-label">Search groups<input aria-label="Search groups" placeholder="Filter by name, path, title or content" value={query} onChange={event => setQuery(event.target.value)} /></label><label className="sort-label">Sort groups<select value={sort} onChange={event => setSort(event.target.value as GroupSort)}><option value="recent">Recent activity</option><option value="tokens">Most tokens</option></select></label><p className="muted">{summary(data.groups, query, data.stale)}</p><GroupTree rows={rows} selectedId={selectedId} onSelect={setSelectedId} /></aside>
    <div className="detail-column">{error && <p role="alert">{error}</p>}{selected ? <GroupDetail group={selected} groups={data.groups} query={query} onDecide={list => void decide(list)} onOpenSession={id => api.session(id)} /> : <p className="muted">Pick a group.</p>}</div>
  </div>;
}
