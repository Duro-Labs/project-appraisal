import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { GroupDetail } from './GroupDetail';
import { g, s } from './fixtures';

test('merge, rename and split send the legacy decisions', async () => {
  const onDecide = vi.fn();
  const a = g('claude:a', { Sessions: [s('claude:a'), s('claude:b')] });
  const other = g('claude:z', { Name: 'Other' });
  render(<GroupDetail group={a} groups={[a, other]} query="" onDecide={onDecide} onOpenSession={vi.fn()} />);
  await userEvent.click(screen.getByRole('button', { name: 'Merge into' }));
  expect(onDecide).toHaveBeenLastCalledWith([{ Kind: 'merge', A: 'claude:a', B: 'claude:z', Name: '' }]);
  await userEvent.type(screen.getByRole('textbox', { name: 'Group name' }), 'Feature X');
  await userEvent.click(screen.getByRole('button', { name: 'Rename' }));
  expect(onDecide).toHaveBeenLastCalledWith([{ Kind: 'name', A: 'claude:a', B: '', Name: 'Feature X' }]);
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select claude:b' }));
  await userEvent.click(screen.getByRole('button', { name: 'Detach selected' }));
  expect(onDecide).toHaveBeenLastCalledWith([{ Kind: 'detach', A: 'claude:b', B: '', Name: '' }]);
});
