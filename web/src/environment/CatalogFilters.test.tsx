import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { CatalogFilters } from './CatalogFilters';

test('filter changes report a complete query', async () => {
  const onChange = vi.fn();
  const sources = [{ ID: 7, Kind: 'import', Label: 'teammate@laptop', Host: '', User: '', Path: '', UpdatedAt: '', Counts: {} }];
  render(<CatalogFilters value={{ kind: '', tool: '', origin: 0 }} sources={sources} onChange={onChange} />);
  await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Origin' }), 'teammate@laptop');
  expect(onChange).toHaveBeenCalledWith({ kind: '', tool: '', origin: 7 });
  await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Tool' }), 'Cursor');
  expect(onChange).toHaveBeenLastCalledWith({ kind: '', tool: 'Cursor', origin: 0 });
});
