import { useEffect, useState } from 'react';
import type { ActionRequest, BackupRun } from '../api/types';
import { useApi } from '../api/client';
import { ActionDialog } from './ActionDialog';
import { actionLabels, request } from './actions';

function runState(run: BackupRun): string {
  if (run.RestoredBy === 'abort') return 'aborted';
  if (run.RestoredBy) return `restored by ${run.RestoredBy}`;
  return run.Finished ? 'kept' : 'unfinished';
}

export function BackupsView() {
  const api = useApi();
  const [runs, setRuns] = useState<BackupRun[] | null>(null);
  const [error, setError] = useState('');
  const [pending, setPending] = useState<ActionRequest | null>(null);
  const [reloads, setReloads] = useState(0);
  useEffect(() => {
    let live = true;
    void api.backups().then(r => { if (live) { setRuns(r); setError(''); } }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, reloads]);
  const close = (applied: boolean) => { setPending(null); if (applied) setReloads(n => n + 1); };
  return <section className="backups"><h2>Backups</h2>{error && <p role="alert">{error}</p>}
    {pending && <ActionDialog request={pending} onClose={close} />}
    {runs === null ? !error && <p className="muted">Loading backups…</p> : runs.length === 0 ? <p className="muted">No backups yet.</p> :
      <table aria-label="Backups"><thead><tr><th>Action</th><th>Created</th><th>Paths</th><th>State</th><th></th></tr></thead>
        <tbody>{runs.map(run => <tr key={run.Run}><td>{actionLabels[run.Action] ?? run.Action}</td><td title={run.Run}>{run.CreatedAt.replace('T', ' ').slice(0, 19)}</td><td>{run.Paths.length}</td><td>{runState(run)}</td>
          <td><button disabled={!run.Finished || Boolean(run.RestoredBy)} onClick={() => setPending(request('restore_backup', { Run: run.Run }))}>Restore</button></td></tr>)}</tbody></table>}
  </section>;
}
