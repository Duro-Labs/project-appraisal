import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { App } from './App';

test('hash routes switch between Sessions and Environment', async () => {
  window.location.hash = '';
  render(<App />);
  expect(screen.getByRole('button', { name: 'Sessions' })).toHaveAttribute('aria-current', 'page');
  await userEvent.click(screen.getByRole('button', { name: 'Environment' }));
  expect(window.location.hash).toBe('#/environment');
  expect(screen.getByRole('button', { name: 'Environment' })).toHaveAttribute('aria-current', 'page');
  expect(screen.getByRole('link', { name: 'Files (legacy)' })).toHaveAttribute('href', '/legacy');
});
