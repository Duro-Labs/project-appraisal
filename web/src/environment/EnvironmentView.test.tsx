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

test('a project workspace offers memory take-over and Global does not', async () => {
  const action = vi.fn().mockResolvedValue({ Action: 'take_over', Refused: '', Run: '', BackupDir: '', Digest: 'd1', DryRun: true, Changes: [], Warnings: [], Backups: [], Commands: [] });
  const api = { ...stubApi, workspaces: vi.fn().mockResolvedValue([
    { ID: 1, Key: 'global', Name: 'Global', Remote: '', Global: true, Paths: [], Counts: {}, TakenOver: {} },
    { ID: 2, Key: 'github.com/example-org/example-app', Name: 'example-app', Remote: 'github.com/example-org/example-app', Global: false, Paths: ['/work/example-app'], Counts: {}, TakenOver: { memory: '2026-12-04T21:00:00Z' } },
  ]), workspaceItems: vi.fn().mockResolvedValue([]), action };
  render(<ApiContext.Provider value={api}><EnvironmentView /></ApiContext.Provider>);
  await screen.findByRole('button', { name: 'Take over hooks' });
  expect(screen.queryByRole('button', { name: 'Take over memories' })).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: /example-app/ }));
  expect(await screen.findByText('Memories taken over 2026-12-04')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Take over memories' }));
  expect(action).toHaveBeenCalledWith(expect.objectContaining({ Action: 'take_over', WorkspaceID: 2, Kind: 'memory', DryRun: true }));
});

test('Global workspace offers rule take-over', async () => {
  const action = vi.fn().mockResolvedValue({ Action: 'take_over', Refused: '', Run: '', BackupDir: '', Digest: '', DryRun: true, Changes: [], Warnings: [], Backups: [], Commands: [] });
  const api = { ...stubApi, workspaces: vi.fn().mockResolvedValue([{ ID: 1, Key: 'global', Name: 'Global', Remote: '', Global: true, Paths: [], Counts: {}, TakenOver: {} }]), workspaceItems: vi.fn().mockResolvedValue([]), action };
  render(<ApiContext.Provider value={api}><EnvironmentView /></ApiContext.Provider>);
  await userEvent.click(await screen.findByRole('button', { name: 'Take over rules' }));
  expect(action).toHaveBeenCalledWith(expect.objectContaining({ Action: 'take_over', WorkspaceID: 1, Kind: 'rule', DryRun: true }));
});

test('a project workspace offers suggestions and Global does not', async () => {
  const suggestions = vi.fn().mockResolvedValue({ Folder: '/work/example-app', Facts: ['go'], Untagged: 0, Picks: [] });
  const api = { ...stubApi, workspaces: vi.fn().mockResolvedValue([
    { ID: 1, Key: 'global', Name: 'Global', Remote: '', Global: true, Paths: [], Counts: {}, TakenOver: {} },
    { ID: 2, Key: 'example-app', Name: 'example-app', Remote: '', Global: false, Paths: ['/work/example-app'], Counts: {}, TakenOver: {} },
  ]), workspaceItems: vi.fn().mockResolvedValue([]), suggestions };
  render(<ApiContext.Provider value={api}><EnvironmentView /></ApiContext.Provider>);
  await screen.findByRole('button', { name: 'Take over hooks' });
  expect(screen.queryByRole('button', { name: 'Suggest' })).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: /example-app/ }));
  await userEvent.click(await screen.findByRole('button', { name: 'Suggest' }));
  expect(await screen.findByText('Nothing in the catalog matches this project.')).toBeInTheDocument();
  expect(suggestions).toHaveBeenCalledWith(2);
});
