import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiContext } from '../api/client';
import { stubApi } from '../test-api';
import { EnvironmentView } from './EnvironmentView';

test('Global workspace offers hook take-over', async () => {
  const action = vi.fn().mockResolvedValue({ Action: 'take_over', Refused: '', Run: '', BackupDir: '', DryRun: true, Changes: [], Warnings: [], Backups: [], Commands: [] });
  const api = { ...stubApi, workspaces: vi.fn().mockResolvedValue([{ ID: 1, Key: 'global', Name: 'Global', Remote: '', Global: true, Paths: [], Counts: {}, TakenOver: {} }]), workspaceItems: vi.fn().mockResolvedValue([]), action };
  render(<ApiContext.Provider value={api}><EnvironmentView /></ApiContext.Provider>);
  await userEvent.click(await screen.findByRole('button', { name: 'Take over hooks' }));
  expect(await screen.findByRole('dialog')).toBeInTheDocument();
  expect(action).toHaveBeenCalledWith(expect.objectContaining({ Action: 'take_over', WorkspaceID: 1, Kind: 'hook', DryRun: true }));
});

test('Global workspace offers plugin take-over', async () => {
  const action = vi.fn().mockResolvedValue({ Action: 'take_over', Refused: '', Run: '', BackupDir: '', DryRun: true, Changes: [], Warnings: [], Backups: [], Commands: [] });
  const api = { ...stubApi, workspaces: vi.fn().mockResolvedValue([{ ID: 1, Key: 'global', Name: 'Global', Remote: '', Global: true, Paths: [], Counts: {}, TakenOver: { plugin: '2026-12-04T00:00:00Z' } }]), workspaceItems: vi.fn().mockResolvedValue([]), action };
  render(<ApiContext.Provider value={api}><EnvironmentView /></ApiContext.Provider>);
  expect(await screen.findByText('Plugins taken over 2026-12-04')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Take over plugins' }));
  expect(action).toHaveBeenCalledWith(expect.objectContaining({ Action: 'take_over', WorkspaceID: 1, Kind: 'plugin', DryRun: true }));
});
