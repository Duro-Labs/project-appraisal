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
  expect(screen.queryByRole('link', { name: 'Files (legacy)' })).toBeNull();
});

test('the Catalog tab has its own route', async () => {
  window.location.hash = '#/catalog';
  render(<App />);
  expect(screen.getByRole('button', { name: 'Catalog' })).toHaveAttribute('aria-current', 'page');
});
