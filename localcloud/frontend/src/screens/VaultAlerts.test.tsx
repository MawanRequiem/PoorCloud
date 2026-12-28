import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { LangProvider } from '../i18n';
import { VaultAlerts } from './VaultAlerts';
import { ListNotifications, ListVaultSecrets } from '../../wailsjs/go/main/App';
import { projects } from '../../wailsjs/go/models';

vi.mock('../../wailsjs/go/main/App', () => ({
  BindVaultSecret: vi.fn().mockResolvedValue(undefined),
  CreateVaultSecret: vi.fn().mockResolvedValue(undefined),
  ListNotifications: vi.fn().mockResolvedValue([]),
  ListVaultSecrets: vi.fn(),
  MarkNotificationsRead: vi.fn().mockResolvedValue(undefined),
  RevokeVaultSecret: vi.fn().mockResolvedValue(undefined),
  RotateVaultSecret: vi.fn().mockResolvedValue(undefined),
}));

beforeEach(() => {
  localStorage.setItem('lc-lang', 'id');
  vi.clearAllMocks();
  vi.mocked(ListVaultSecrets).mockResolvedValue([projects.VaultItem.createFrom({ id: 'secret-1', name: 'Deploy token', storageMode: 'secure', version: 1, consumers: [] }), projects.VaultItem.createFrom({ id: 'secret-2', name: 'Session token', storageMode: 'session', version: 1, consumers: [] })]);
  vi.mocked(ListNotifications).mockResolvedValue([]);
});

it('provides translated vault actions with explicit non-submit controls', async () => {
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[]} onSelect={() => {}} /></LangProvider>);

  const store = await screen.findByRole('button', { name: 'Simpan kredensial' });
  expect(store.getAttribute('type')).toBe('submit');
  expect(screen.getByLabelText('Rahasia').getAttribute('type')).toBe('password');
  expect(screen.getByLabelText('Rahasia').getAttribute('autocomplete')).toBe('new-password');
  expect(screen.getByText('OS Keyring (Aman) · 0 pengguna')).toBeTruthy();
  expect(screen.getByText('Memori Sesi Saja · 0 pengguna')).toBeTruthy();

  fireEvent.click(within(screen.getByText('Deploy token', { selector: 'span' }).parentElement!).getByRole('button', { name: 'Tinjau rotasi' }));
  expect(screen.getByRole('heading', { name: 'Rotasi Deploy token' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Batal' }).getAttribute('type')).toBe('button');
  expect(screen.getByRole('button', { name: 'Setujui rotasi' }).getAttribute('type')).toBe('submit');
});
