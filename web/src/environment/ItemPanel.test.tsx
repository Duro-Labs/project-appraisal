import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiContext } from '../api/client';
import { stubApi } from '../test-api';
import { ItemPanel } from './ItemPanel';

const workspaces = [
  { ID: 1, Key: 'global', Name: 'Global', Remote: '', Global: true, Paths: [], Counts: {}, TakenOver: {} },
  { ID: 2, Key: 'github.com/example-org/example-app', Name: 'example-app', Remote: 'github.com/example-org/example-app', Global: false, Paths: ['/work/example-app'], Counts: {}, TakenOver: {} },
];
const version = (ID: number) => ({ ID, Digest: `${ID}`.repeat(64).slice(0, 64), CreatedAt: '2026-12-01T00:00:00Z', Notes: [], Files: [], Origins: [] });
const detail = (Kind: string) => ({
  Item: { ID: 7, Key: 'skill:release-notes', Kind, Name: 'release-notes', Description: '', Tools: ['Claude', 'Codex', 'Cursor'], Versions: 2, Origins: [] },
  Versions: [version(1), version(2)], FoundIn: [], Bindings: [],
  Placements: [{ ID: 9, WorkspaceID: 1, VersionID: 1, Workspace: 'Global', State: 'active', Tools: ['Claude'], Locations: ['claude'], Paths: ['/h/.claude/skills/release-notes'], Drift: [{ Path: '/h/.claude/skills/release-notes/SKILL.md', Status: 'changed' }] }],
});
const dryRun = { Action: '', Refused: '', Run: '', BackupDir: '', DryRun: true, Changes: [], Warnings: [], Backups: [], Commands: [] };

test('placement and activation buttons send the matching requests', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const api = { ...stubApi, item: vi.fn().mockResolvedValue(detail('skill')), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  const placement = await screen.findByRole('region', { name: 'Placement in Global' });
  expect(placement).toHaveTextContent('Drift: changed /h/.claude/skills/release-notes/SKILL.md');
  await userEvent.click(within(placement).getByRole('button', { name: 'Revert drift' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'revert_drift', ItemID: 7, WorkspaceID: 1, DryRun: true }));
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Project' }), 'example-app');
  await userEvent.click(screen.getByRole('checkbox', { name: 'Codex' }));
  await userEvent.click(screen.getByRole('button', { name: 'Add to project' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'add_to_project', ItemID: 7, WorkspaceID: 2, Tools: ['Claude', 'Cursor'] }));
});

test('kinds without projection say so', async () => {
  const api = { ...stubApi, item: vi.fn().mockResolvedValue({ ...detail('rule'), Placements: [] }) };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  expect(await screen.findByText('Actions for rules arrive in a later phase.')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Make global' })).toBeNull();
});
