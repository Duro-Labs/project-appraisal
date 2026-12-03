import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiContext } from '../api/client';
import { stubApi } from '../test-api';
import { BackupsView } from './BackupsView';

test('lists runs and restores one that was not restored yet', async () => {
  const runs = [
    { Run: 'r2', Action: 'take_over', Dir: '/b/take_over/r2', RestoredBy: '', CreatedAt: '2026-12-03T10:00:00Z', Finished: true, Paths: [{ Path: '/h/x', Before: 'dir', After: 'absent' }] },
    { Run: 'r1', Action: 'make_global', Dir: '/b/make_global/r1', RestoredBy: 'r3', CreatedAt: '2026-12-03T09:00:00Z', Finished: true, Paths: [] },
  ];
  const action = vi.fn().mockResolvedValue({ Action: 'restore_backup', Refused: '', Run: '', BackupDir: '', DryRun: true, Changes: [], Warnings: [], Backups: [], Commands: [] });
  render(<ApiContext.Provider value={{ ...stubApi, backups: vi.fn().mockResolvedValue(runs), action }}><BackupsView /></ApiContext.Provider>);
  const table = await screen.findByRole('table', { name: 'Backups' });
  const restored = within(table).getByRole('row', { name: /Make global/ });
  expect(restored).toHaveTextContent('restored by r3');
  expect(within(restored).getByRole('button', { name: 'Restore' })).toBeDisabled();
  await userEvent.click(within(within(table).getByRole('row', { name: /Take over skills/ })).getByRole('button', { name: 'Restore' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'restore_backup', Run: 'r2', DryRun: true }));
});

test('disables Restore for unfinished and aborted runs', async () => {
  const runs = [
    { Run: 'r5', Action: 'take_over', Dir: '/b/take_over/r5', RestoredBy: '', CreatedAt: '2026-12-03T11:00:00Z', Finished: false, Paths: [] },
    { Run: 'r4', Action: 'make_global', Dir: '/b/make_global/r4', RestoredBy: 'abort', CreatedAt: '2026-12-03T10:00:00Z', Finished: false, Paths: [] },
  ];
  render(<ApiContext.Provider value={{ ...stubApi, backups: vi.fn().mockResolvedValue(runs) }}><BackupsView /></ApiContext.Provider>);
  const table = await screen.findByRole('table', { name: 'Backups' });
  const unfinished = within(table).getByRole('row', { name: /unfinished/ });
  expect(within(unfinished).getByRole('button', { name: 'Restore' })).toBeDisabled();
  const aborted = within(table).getByRole('row', { name: /aborted/ });
  expect(within(aborted).getByRole('button', { name: 'Restore' })).toBeDisabled();
});
