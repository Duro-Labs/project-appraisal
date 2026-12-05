import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiContext } from '../api/client';
import { stubApi } from '../test-api';
import { SuggestDialog } from './SuggestDialog';

const picks = [
  { ItemID: 1, Kind: 'skill', Name: 'go-style', Description: 'Go style', Group: 'go', Tools: ['Claude', 'Codex'], Extra: false, Placed: false },
  { ItemID: 2, Kind: 'skill', Name: 'review', Description: '', Group: 'core', Tools: ['Claude'], Extra: false, Placed: true },
  { ItemID: 3, Kind: 'rule', Name: 'deploy', Description: '', Group: 'go', Tools: ['Claude'], Extra: true, Placed: false },
];

test('adds the checked suggestions to the project with their tools', async () => {
  const action = vi.fn().mockResolvedValue({ Action: 'add_to_project', Refused: '', Run: 'r1', BackupDir: '', Digest: '', DryRun: false, Changes: [], Warnings: [], Backups: [], Commands: [] });
  const api = { ...stubApi, suggestions: vi.fn().mockResolvedValue({ Folder: '/work/app', Facts: ['git', 'go'], Untagged: 2, Picks: picks }), action };
  const onClose = vi.fn();
  render(<ApiContext.Provider value={api}><SuggestDialog workspaceId={7} onClose={onClose} /></ApiContext.Provider>);
  expect(await screen.findByText(/detected git go/)).toBeInTheDocument();
  expect(screen.getByText(/2 catalog items have no tags yet/)).toBeInTheDocument();
  expect(screen.getByRole('checkbox', { name: /review/ })).toBeDisabled();
  expect(screen.getByRole('checkbox', { name: /deploy/ })).not.toBeChecked();
  await userEvent.click(screen.getByRole('button', { name: 'Add 1 to project' }));
  expect(action).toHaveBeenCalledTimes(1);
  expect(action).toHaveBeenCalledWith(expect.objectContaining({ Action: 'add_to_project', ItemID: 1, WorkspaceID: 7, Tools: ['Claude', 'Codex'], DryRun: false }));
  expect(await screen.findByText('Added go-style')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Close' }));
  expect(onClose).toHaveBeenCalledWith(true);
});

test('reports an item the action refuses', async () => {
  const action = vi.fn().mockResolvedValue({ Action: 'add_to_project', Refused: 'no project location', Run: '', BackupDir: '', Digest: '', DryRun: false, Changes: [], Warnings: [], Backups: [], Commands: [] });
  const api = { ...stubApi, suggestions: vi.fn().mockResolvedValue({ Folder: '/work/app', Facts: [], Untagged: 0, Picks: picks }), action };
  render(<ApiContext.Provider value={api}><SuggestDialog workspaceId={7} onClose={vi.fn()} /></ApiContext.Provider>);
  await userEvent.click(await screen.findByRole('checkbox', { name: /deploy/ }));
  await userEvent.click(screen.getByRole('button', { name: 'Add 2 to project' }));
  expect(await screen.findByText('Kept go-style: no project location')).toBeInTheDocument();
  expect(action).toHaveBeenCalledTimes(2);
});
