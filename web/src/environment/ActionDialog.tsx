import { useEffect, useRef, useState } from 'react';
import type { ActionRequest, ActionResult } from '../api/types';
import { useApi } from '../api/client';
import { actionLabels, opLabels } from './actions';

export function ActionDialog({ request, onClose }: { request: ActionRequest; onClose: (applied: boolean) => void }) {
  const api = useApi();
  const [plan, setPlan] = useState<ActionResult | null>(null);
  const [applied, setApplied] = useState<ActionResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [applyRefused, setApplyRefused] = useState(false);
  const dialogRef = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = dialogRef.current;
    if (dialog?.showModal) dialog.showModal();
    else dialog?.setAttribute('open', '');
    return () => { if (dialog?.open && dialog.close) dialog.close(); };
  }, []);
  useEffect(() => {
    let live = true;
    setPlan(null); setApplied(null); setError(''); setApplyRefused(false);
    void api.action({ ...request, DryRun: true }).then(r => { if (live) setPlan(r); }).catch(e => { if (live) setError(String(e)); });
    return () => { live = false; };
  }, [api, request]);
  const apply = async () => {
    setBusy(true);
    try {
      const result = await api.action({ ...request, DryRun: false, Expect: plan?.Digest ?? '' });
      if (result.Refused) { setError(result.Refused); setApplyRefused(true); } else setApplied(result);
    } catch (e) { setError(String(e)); }
    setBusy(false);
  };
  const label = actionLabels[request.Action] ?? request.Action;
  const close = <button onClick={() => onClose(Boolean(applied))}>Close</button>;
  let body;
  if (applied) body = <><p>{applied.Run ? `Applied · backup ${applied.Run}` : 'Applied'}</p>{close}</>;
  else if (plan?.Refused) body = <><p role="alert">{plan.Refused}</p>{close}</>;
  else if (!plan) body = error ? <><p role="alert">{error}</p>{close}</> : <p className="muted">Checking…</p>;
  else body = <>
    {plan.Changes.length === 0 ? <p>Nothing to change</p> : <ul aria-label="Changes">{plan.Changes.map((c, i) => <li key={i}>{opLabels[c.Op] ?? c.Op} {c.Path}{c.Detail && <> <span className="muted">{c.Detail}</span></>}</li>)}</ul>}
    {plan.Warnings.length > 0 && <ul aria-label="Warnings">{plan.Warnings.map((w, i) => <li key={i}>{w}</li>)}</ul>}
    {plan.Backups.length > 0 && <p className="muted">Backs up {plan.Backups.length} paths to {plan.BackupDir}</p>}
    {error && <p role="alert">{error}</p>}
    <div className="dialog-buttons"><button disabled={busy || applyRefused || plan.Changes.length === 0} onClick={() => void apply()}>Apply</button><button disabled={busy} onClick={() => onClose(false)}>Cancel</button></div>
  </>;
  return <dialog ref={dialogRef} aria-modal="true" aria-label={`Review: ${label}`} className="action-dialog" onCancel={e => { e.preventDefault(); if (!busy) onClose(Boolean(applied)); }}><h3>Review: {label}</h3>{body}</dialog>;
}
