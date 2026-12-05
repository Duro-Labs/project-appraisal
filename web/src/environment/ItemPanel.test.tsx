import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiContext } from '../api/client';
import { stubApi } from '../test-api';
import { ItemPanel } from './ItemPanel';

const workspaces = [
  { ID: 1, Key: 'global', Name: 'Global', Remote: '', Global: true, Paths: [], Counts: {}, TakenOver: {}, LastSessionAt: '' },
  { ID: 2, Key: 'github.com/example-org/example-app', Name: 'example-app', Remote: 'github.com/example-org/example-app', Global: false, Paths: ['/work/example-app'], Counts: {}, TakenOver: {}, LastSessionAt: '' },
];
const version = (ID: number) => ({ ID, Digest: `${ID}`.repeat(64).slice(0, 64), CreatedAt: '2026-12-01T00:00:00Z', Notes: [], Files: [], Origins: [] });
const detail = (Kind: string) => ({
  Item: { ID: 7, Key: 'skill:release-notes', Kind, Name: 'release-notes', Description: '', Tools: ['Claude', 'Codex', 'Cursor'], Versions: 2, Origins: [], Source: '', SourceState: '', SourceError: '', Placements: [] },
  Source: '', SourceState: '', SourceError: '', SourceVersionID: 0,
  Versions: [version(1), version(2)], FoundIn: [], Bindings: [],
  Placements: [{ ID: 9, WorkspaceID: 1, VersionID: 1, Workspace: 'Global', State: 'active', Follow: true, Behind: false, Tools: ['Claude'], Locations: ['claude'], Paths: ['/h/.claude/skills/release-notes'], Drift: [{ Path: '/h/.claude/skills/release-notes/SKILL.md', Status: 'changed', Detail: '' }] }],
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

test('rules take a section edit location and can be added to a project', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const api = { ...stubApi, item: vi.fn().mockResolvedValue({ ...detail('rule'), Placements: [] }), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  await userEvent.type(await screen.findByRole('textbox', { name: 'Edit location (file or file#section)' }), '/fixture/RULES.md#testing');
  await userEvent.click(screen.getByRole('button', { name: 'Set edit location' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'set_source', Path: '/fixture/RULES.md#testing' }));
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  await userEvent.click(screen.getByRole('button', { name: 'Add to project' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'add_to_project', ItemID: 7, WorkspaceID: 2 }));
});

test('skills can set an edit location', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const api = { ...stubApi, item: vi.fn().mockResolvedValue(detail('skill')), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  await userEvent.type(await screen.findByRole('textbox', { name: 'Edit location' }), '/fixture/edit/x');
  await userEvent.click(screen.getByRole('button', { name: 'Set edit location' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'set_source', ItemID: 7, Path: '/fixture/edit/x', DryRun: true }));
  expect(screen.queryByRole('button', { name: 'Clear' })).toBeNull();
});

test('a set edit location can be cleared and shows its state', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const api = { ...stubApi, item: vi.fn().mockResolvedValue({ ...detail('skill'), Source: '/fixture/edit/x', SourceState: 'newer' }), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  expect(await screen.findByText('Edit location: newer than the catalog')).toBeInTheDocument();
  expect(screen.getByRole('textbox', { name: 'Edit location' })).toHaveValue('/fixture/edit/x');
  await userEvent.click(screen.getByRole('button', { name: 'Clear' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'set_source', ItemID: 7, Path: '' }));
});

test('behind or pinned placements offer source actions', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const d = detail('skill');
  d.Placements[0] = { ...d.Placements[0], Behind: true, Follow: false };
  const api = { ...stubApi, item: vi.fn().mockResolvedValue(d), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  const placement = await screen.findByRole('region', { name: 'Placement in Global' });
  expect(placement).toHaveTextContent('pinned');
  await userEvent.click(within(placement).getByRole('button', { name: 'Update from source' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'update_from_source', ItemID: 7, WorkspaceID: 1 }));
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  await userEvent.click(within(placement).getByRole('button', { name: 'Follow source' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'follow_source', ItemID: 7, WorkspaceID: 1 }));
});

test('an unreadable edit location shows its error and can still be cleared', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const api = { ...stubApi, item: vi.fn().mockResolvedValue({ ...detail('skill'), Source: '/fixture/edit/x', SourceState: 'unreadable', SourceError: 'open /fixture/edit/x/locked: permission denied' }), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  expect(await screen.findByText('Edit location unreadable: open /fixture/edit/x/locked: permission denied')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Clear' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'set_source', ItemID: 7, Path: '' }));
});

test('hooks show script actions and the drift location', async () => {
  const hook = detail('hook');
  hook.Item.Name = 'fmt-guard.sh';
  hook.Placements[0] = { ...hook.Placements[0], Paths: ['/fixture/settings.json'], Drift: [{ Path: '/fixture/settings.json', Status: 'changed', Detail: 'PreToolUse Bash' }] };
  const api = { ...stubApi, item: vi.fn().mockResolvedValue(hook) };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  expect(await screen.findByRole('textbox', { name: 'Edit location (script)' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Make global' })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Add to project' })).toBeNull();
  expect(screen.queryByRole('combobox', { name: 'Project' })).toBeNull();
  expect(screen.getByRole('region', { name: 'Placement in Global' })).toHaveTextContent('changed · PreToolUse Bash');
});

const cap = (Tool: string, Op: string, Scope: string, Supported: boolean, Reason = '') => ({ Tool, Kind: 'plugin', Scope, Op, Supported, Setting: Supported ? 'enabledPlugins' : '', Reason });
const pluginDetail = (exclusions: unknown[] = []) => ({
  ...detail('plugin'),
  Item: { ...detail('plugin').Item, Key: 'plugin:fixture@market', Name: 'fixture@market', Tools: ['Claude'] },
  Versions: [version(1)],
  Placements: [{ ID: 9, WorkspaceID: 1, VersionID: 1, Workspace: 'Global', State: 'active', Follow: true, Behind: false, Tools: ['Claude'], Locations: ['Claude'], Paths: ['/h/.claude/settings.json'], Drift: [] }],
  Capabilities: [cap('Claude', 'activate', 'global', true), cap('Codex', 'activate', 'global', false, 'plugins for Codex and Cursor are not managed'),
    cap('Claude', 'exclude', 'project', true), cap('Codex', 'exclude', 'project', false, 'plugins for Codex and Cursor are not managed')],
  Exclusions: exclusions,
});

test('plugins exclude from a project with unsupported tools disabled and explained', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const api = { ...stubApi, item: vi.fn().mockResolvedValue(pluginDetail()), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  const section = (await screen.findByRole('heading', { name: 'Exclude from project' })).parentElement!;
  const codex = within(section).getByRole('checkbox', { name: 'Codex' });
  expect(codex).toBeDisabled();
  expect(section).toHaveTextContent('Codex (plugins for Codex and Cursor are not managed)');
  expect(screen.queryByRole('textbox', { name: 'Edit location' })).toBeNull();
  await userEvent.click(within(section).getByRole('button', { name: 'Exclude from project' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'exclude', ItemID: 7, WorkspaceID: 2, Tools: ['Claude'], DryRun: true }));
});

test('an exclusion shows its files and offers undo and drift actions', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const x = { WorkspaceID: 2, Workspace: 'example-app', State: 'drift', Tools: ['Claude'], Paths: ['/work/example-app/.claude/settings.local.json'], Drift: [{ Path: '/work/example-app/.claude/settings.local.json', Status: 'missing', Detail: 'enabledPlugins · fixture@market' }] };
  const api = { ...stubApi, item: vi.fn().mockResolvedValue(pluginDetail([x])), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  const view = await screen.findByRole('region', { name: 'Exclusion in example-app' });
  expect(view).toHaveTextContent('Drift: missing · enabledPlugins · fixture@market');
  await userEvent.click(within(view).getByRole('button', { name: 'Revert drift' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'revert_drift', ItemID: 7, WorkspaceID: 2, Kind: 'exclusion' }));
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('combobox', { name: 'Exclude from' })).toBeNull();
  await userEvent.click(within(view).getByRole('button', { name: 'Undo exclusion' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'unexclude', ItemID: 7, WorkspaceID: 2 }));
});

test('a memory offers Add to project only, for Claude', async () => {
  const action = vi.fn().mockResolvedValue(dryRun);
  const memory = { ...detail('memory'), Item: { ...detail('memory').Item, Name: 'deploy-notes.md', Tools: ['Claude'] }, Placements: [] };
  const api = { ...stubApi, item: vi.fn().mockResolvedValue(memory), action };
  render(<ApiContext.Provider value={api}><ItemPanel itemId={7} workspaces={workspaces} onChanged={() => {}} /></ApiContext.Provider>);
  await userEvent.click(await screen.findByRole('button', { name: 'Add to project' }));
  expect(action).toHaveBeenLastCalledWith(expect.objectContaining({ Action: 'add_to_project', ItemID: 7, WorkspaceID: 2, Tools: ['Claude'] }));
  expect(screen.queryByRole('button', { name: 'Make global' })).toBeNull();
  expect(screen.queryByRole('textbox', { name: /Edit location/ })).toBeNull();
  expect(screen.queryByRole('checkbox', { name: 'Claude' })).toBeNull();
});
