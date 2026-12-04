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
