import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ItemList } from './ItemList';

const row = (over: object) => ({ ItemID: 1, Kind: 'skill', Name: 'release-notes', Description: '', Tools: ['Claude', 'Codex'], State: 'unmanaged', Reason: '', Builtin: '', Paths: [], PlacementID: 0, VersionID: 0, ...over });
test('items group by kind; absent catalog items cannot open', async () => {
  const onSelect = vi.fn();
  render(<ItemList rows={[row({}), row({ ItemID: 0, Name: 'scratch', State: 'not_ingested', Reason: 'no tool loads it' }), row({ ItemID: 2, Kind: 'hook', Name: 'guard.sh' })]} onSelect={onSelect} />);
  expect(screen.getByRole('heading', { name: 'Skills (2)' })).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Hooks (1)' })).toBeInTheDocument();
  expect(screen.getByText('no tool loads it')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: /scratch/ })).toBeDisabled();
  await userEvent.click(screen.getByRole('button', { name: /release-notes/ }));
  expect(onSelect).toHaveBeenCalledWith(1);
});

test('catalog rows show placements, source state and pins', () => {
  const item = { ID: 4, Key: 'skill:create-pr', Kind: 'skill', Name: 'create-pr', Description: '', Tools: ['Claude'], Versions: 2, Origins: [], Source: '/fixture/edit/create-pr', SourceState: 'newer', SourceError: '',
    LastSessionAt: '', Placements: [{ WorkspaceID: 1, Workspace: 'Global', State: 'active', Follow: false, Behind: true }] };
  render(<ItemList rows={[item]} onSelect={() => {}} />);
  const row = screen.getByRole('button', { name: /create-pr/ });
  expect(row).toHaveTextContent('Global');
  expect(row).toHaveTextContent('newer in source');
  expect(row).toHaveTextContent('pinned');
});

test('unplaced catalog rows say so', () => {
  const item = { ID: 5, Key: 'skill:x', Kind: 'skill', Name: 'x', Description: '', Tools: [], Versions: 1, Origins: [], Source: '', SourceState: 'missing', SourceError: '', LastSessionAt: '', Placements: [] };
  render(<ItemList rows={[item]} onSelect={() => {}} />);
  expect(screen.getByRole('button', { name: /x/ })).toHaveTextContent('not placed');
  expect(screen.getByRole('button', { name: /x/ })).toHaveTextContent('source missing');
});

test('catalog rows flag an unreadable edit location', () => {
  const item = { ID: 6, Key: 'skill:y', Kind: 'skill', Name: 'y', Description: '', Tools: [], Versions: 1, Origins: [], Source: '/fixture/edit/y', SourceState: 'unreadable', SourceError: 'permission denied', LastSessionAt: '', Placements: [] };
  render(<ItemList rows={[item]} onSelect={() => {}} />);
  expect(screen.getByRole('button', { name: /y/ })).toHaveTextContent('unreadable');
});

test('catalog rows flag an edit location that matches an earlier version', () => {
  const item = { ID: 7, Key: 'skill:z', Kind: 'skill', Name: 'z', Description: '', Tools: [], Versions: 2, Origins: [], Source: '/fixture/edit/z', SourceState: 'older', SourceError: '', LastSessionAt: '', Placements: [] };
  render(<ItemList rows={[item]} onSelect={() => {}} />);
  const row = screen.getByRole('button', { name: /z/ });
  expect(row).toHaveTextContent('older in source');
  expect(row).not.toHaveTextContent('newer in source');
});
