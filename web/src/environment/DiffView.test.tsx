import { render, screen } from '@testing-library/react';
import { DiffView } from './DiffView';

test('diff rows show operations and binary files stay distinct', () => {
  render(<DiffView diff={{ A: 1, B: 2, Files: [
    { Path: 'SKILL.md', Status: 'changed', Note: '', Binary: false, Rows: [
      { Op: 'equal', Left: 'one', Right: 'one', LeftLine: 1, RightLine: 1 },
      { Op: 'replace', Left: 'two', Right: 'TWO', LeftLine: 2, RightLine: 2 },
      { Op: 'insert', Left: '', Right: 'four', LeftLine: 0, RightLine: 4 },
    ] },
    { Path: 'logo.png', Status: 'changed', Note: '', Binary: true, Rows: [] },
    { Path: 'same.md', Status: 'same', Note: '', Binary: false, Rows: [] },
  ] }} />);
  const table = screen.getByRole('table', { name: 'diff SKILL.md' });
  expect(table.querySelectorAll('tr.op-replace')).toHaveLength(1);
  expect(table.querySelector('tr.op-insert')?.textContent).toContain('four');
  expect(screen.getByText('binary file differs')).toBeInTheDocument();
  expect(screen.queryByRole('table', { name: 'diff same.md' })).toBeNull();
});
