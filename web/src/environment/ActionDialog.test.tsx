import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiContext } from '../api/client';
import { stubApi } from '../test-api';
import { ActionDialog } from './ActionDialog';
import { request } from './actions';

const result = (over: object) => ({ Action: 'make_global', Refused: '', Run: '', BackupDir: '/b/make_global/next', DryRun: true,
  Changes: [{ Op: 'write', Path: '/h/.claude/skills/release-notes/SKILL.md', Detail: '' }],
  Warnings: ['also reaches Cursor: no location reaches only the requested tools'], Backups: ['/h/.claude/skills/release-notes/SKILL.md'], Commands: [], ...over });

test('shows the dry run, then applies the same request', async () => {
  const action = vi.fn().mockResolvedValueOnce(result({})).mockResolvedValueOnce(result({ DryRun: false, Run: 'r1' }));
  const onClose = vi.fn();
  render(<ApiContext.Provider value={{ ...stubApi, action }}><ActionDialog request={request('make_global', { ItemID: 3, Tools: ['Claude'] })} onClose={onClose} /></ApiContext.Provider>);
  const dialog = await screen.findByRole('dialog', { name: 'Review: Make global' });
  expect(await within(dialog).findByRole('list', { name: 'Changes' })).toHaveTextContent('write /h/.claude/skills/release-notes/SKILL.md');
  expect(within(dialog).getByText(/also reaches Cursor/)).toBeInTheDocument();
  expect(within(dialog).getByText('Backs up 1 paths to /b/make_global/next')).toBeInTheDocument();
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'make_global', DryRun: true, ItemID: 3 }));
  await userEvent.click(within(dialog).getByRole('button', { name: 'Apply' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ DryRun: false, ItemID: 3, Tools: ['Claude'] }));
  expect(await within(dialog).findByText('Applied · backup r1')).toBeInTheDocument();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
  expect(onClose).toHaveBeenCalledWith(true);
});

test('a refusal shows why and offers no Apply', async () => {
  const action = vi.fn().mockResolvedValue(result({ Refused: 'location claude is not confirmed by the live probe', Changes: [] }));
  render(<ApiContext.Provider value={{ ...stubApi, action }}><ActionDialog request={request('make_global', { ItemID: 3 })} onClose={() => {}} /></ApiContext.Provider>);
  expect(await screen.findByRole('alert')).toHaveTextContent('not confirmed');
  expect(screen.queryByRole('button', { name: 'Apply' })).toBeNull();
});

test('an apply-time refusal disables Apply until another dry run', async () => {
  const action = vi.fn().mockResolvedValueOnce(result({})).mockResolvedValueOnce(result({ DryRun: false, Refused: 'changed since planning' }));
  render(<ApiContext.Provider value={{ ...stubApi, action }}><ActionDialog request={request('make_global', { ItemID: 3 })} onClose={() => {}} /></ApiContext.Provider>);
  const dialog = await screen.findByRole('dialog');
  const apply = await within(dialog).findByRole('button', { name: 'Apply' });
  await userEvent.click(apply);
  expect(await within(dialog).findByRole('alert')).toHaveTextContent('changed since planning');
  expect(apply).toBeDisabled();
  await userEvent.click(apply);
  expect(action).toHaveBeenCalledTimes(2);
});

test('an applied action without a backup run says only Applied', async () => {
  const action = vi.fn().mockResolvedValueOnce(result({ Action: 'set_source', Backups: [], Warnings: [] })).mockResolvedValueOnce(result({ Action: 'set_source', DryRun: false, Run: '' }));
  render(<ApiContext.Provider value={{ ...stubApi, action }}><ActionDialog request={request('set_source', { ItemID: 3, Path: '/fixture/edit/x' })} onClose={() => {}} /></ApiContext.Provider>);
  const dialog = await screen.findByRole('dialog');
  await userEvent.click(await within(dialog).findByRole('button', { name: 'Apply' }));
  expect(await within(dialog).findByText('Applied')).toBeInTheDocument();
  expect(within(dialog).queryByText(/backup/)).toBeNull();
});

test('apply sends the dry run digest so a changed plan is refused', async () => {
  const action = vi.fn().mockResolvedValueOnce(result({ Digest: 'abc123', Changes: [{ Op: 'claim_memory', Path: '/h/.claude/projects/p/memory/deploy-notes.md', Detail: '' }] }))
    .mockResolvedValueOnce(result({ DryRun: false, Refused: 'the plan changed since the dry run: review it again' }));
  render(<ApiContext.Provider value={{ ...stubApi, action }}><ActionDialog request={request('take_over', { WorkspaceID: 2, Kind: 'memory' })} onClose={() => {}} /></ApiContext.Provider>);
  const dialog = await screen.findByRole('dialog');
  expect(await within(dialog).findByRole('list', { name: 'Changes' })).toHaveTextContent('claim memory /h/.claude/projects/p/memory/deploy-notes.md');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Apply' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ DryRun: false, Expect: 'abc123' }));
  expect(await within(dialog).findByRole('alert')).toHaveTextContent('the plan changed since the dry run');
});
