import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiContext } from '../api/client';
import type { CatalogItem } from '../api/types';
import { stubApi } from '../test-api';
import { CatalogView } from './CatalogView';

const item = (over: Partial<CatalogItem>): CatalogItem => ({ ID: 1, Key: 'skill:release-notes', Kind: 'skill', Name: 'release-notes', Description: 'Draft release notes', Tools: ['Claude'], Versions: 1, Origins: [], Source: '', SourceState: '', SourceError: '', Placements: [], ...over });
const rows = [item({}), item({ ID: 2, Key: 'hook:guard.sh', Kind: 'hook', Name: 'guard.sh', Description: 'Blocks history rewrites' }), item({ ID: 3, Key: 'rule:RULES.md#behavior', Kind: 'rule', Name: 'Behavior', Description: '' })];

function renderView() {
  const api = { ...stubApi, catalogItems: vi.fn(() => Promise.resolve(rows)), sources: () => Promise.resolve([]), workspaces: () => Promise.resolve([]) };
  render(<ApiContext.Provider value={api}><CatalogView /></ApiContext.Provider>);
  return api;
}

test('lists every kind grouped with counts', async () => {
  renderView();
  expect(await screen.findByRole('heading', { name: 'Skills (1)' })).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Rules (1)' })).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Hooks (1)' })).toBeInTheDocument();
  expect(screen.getByText('3 items')).toBeInTheDocument();
});

test('search matches name, description and key, case-insensitively', async () => {
  renderView();
  const search = await screen.findByRole('searchbox', { name: 'Search' });
  await userEvent.type(search, 'HISTORY');
  expect(screen.getByRole('button', { name: /guard\.sh/ })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /release-notes/ })).toBeNull();
  expect(screen.getByText('1 of 3 items')).toBeInTheDocument();
  await userEvent.clear(search);
  await userEvent.type(search, 'rules.md#');
  expect(screen.getByRole('button', { name: /Behavior/ })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /guard\.sh/ })).toBeNull();
});
