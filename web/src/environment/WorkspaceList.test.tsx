import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { Workspace } from '../api/types';
import { WorkspaceList } from './WorkspaceList';

const workspace = (ID: number, Name: string, LastSessionAt: string, Global = false): Workspace => ({
  ID, Name, Key: Global ? 'global' : Name, Remote: '', Global, Paths: [], Counts: {}, TakenOver: {}, LastSessionAt,
});

test('Global stays first and projects sort by recent session or name', async () => {
  const workspaces = [workspace(1, 'Global', '', true), workspace(2, 'alpha', '2026-01-01T00:00:00Z'), workspace(3, 'zulu', '2026-04-01T00:00:00Z')];
  render(<WorkspaceList workspaces={workspaces} selected={null} onSelect={() => {}} />);
  const nav = screen.getByRole('navigation', { name: 'Workspaces' });
  expect(within(nav).getAllByRole('button').map(button => button.textContent?.trim())).toEqual(['Global 0', 'zulu 0', 'alpha 0', 'Backups']);
  await userEvent.selectOptions(within(nav).getByRole('combobox', { name: 'Sort workspaces' }), 'name');
  expect(within(nav).getAllByRole('button').map(button => button.textContent?.trim())).toEqual(['Global 0', 'alpha 0', 'zulu 0', 'Backups']);
});
