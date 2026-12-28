import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { LangProvider } from '../i18n';
import { VaultAlerts } from './VaultAlerts';
import { BindVaultSecret, CreateVaultSecret, ListNotifications, ListVaultSecrets, RevokeVaultSecret, RotateVaultSecret } from '../../wailsjs/go/main/App';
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
  expect(screen.getByRole('button', { name: 'Izinkan dan hubungkan' }).getAttribute('type')).toBe('submit');

  fireEvent.click(within(screen.getByText('Deploy token', { selector: 'span' }).parentElement!).getByRole('button', { name: 'Tinjau rotasi' }));
  expect(screen.getByRole('heading', { name: 'Rotasi Deploy token' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Batal' }).getAttribute('type')).toBe('button');
  expect(screen.getByRole('button', { name: 'Setujui rotasi' }).getAttribute('type')).toBe('submit');
});

it('stores credentials and approves a rotation using Indonesian labels', async () => {
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[]} onSelect={() => {}} /></LangProvider>);

  await screen.findByText('Deploy token', { selector: 'span' });
  fireEvent.change(screen.getByLabelText('Nama'), { target: { value: 'Release token' } });
  fireEvent.change(screen.getByLabelText('Rahasia'), { target: { value: 'fake-secret-store' } });
  fireEvent.click(screen.getByRole('button', { name: 'Simpan kredensial' }));
  await waitFor(() => expect(CreateVaultSecret).toHaveBeenCalledWith('Release token', 'fake-secret-store', 'secure'));

  fireEvent.click(within(screen.getByText('Deploy token', { selector: 'span' }).parentElement!).getByRole('button', { name: 'Tinjau rotasi' }));
  fireEvent.change(screen.getByLabelText('Rahasia baru'), { target: { value: 'fake-secret-rotation' } });
  fireEvent.click(screen.getByRole('button', { name: 'Setujui rotasi' }));
  await waitFor(() => expect(RotateVaultSecret).toHaveBeenCalledWith('secret-1', 'fake-secret-rotation', 1, []));
});

it('requires Indonesian confirmation before revoking an authorized credential', async () => {
  const consumer = { projectID: 'project-1', serviceID: 'api', envKey: 'DEPLOY_TOKEN' };
  vi.mocked(ListVaultSecrets).mockResolvedValue([projects.VaultItem.createFrom({ id: 'secret-1', name: 'Deploy token', storageMode: 'secure', version: 1, consumers: [consumer] })]);
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[]} onSelect={() => {}} /></LangProvider>);

  await screen.findByText('Deploy token', { selector: 'span' });
  fireEvent.click(screen.getByText('Layanan yang diizinkan'));
  fireEvent.click(within(screen.getByText(/Deploy token.*project-1.*api.*DEPLOY_TOKEN/).parentElement!).getByRole('button', { name: 'Cabut' }));
  expect(confirm).toHaveBeenCalledWith('Cabut DEPLOY_TOKEN dari api?');
  expect(RevokeVaultSecret).not.toHaveBeenCalled();
  confirm.mockRestore();
});

it('binds a selected credential to its selected project and service', async () => {
  const service = { serviceID: 'api' };
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[{ projectID: 'project-1', name: 'Project One', config: { services: [service] } } as never]} onSelect={() => {}} /></LangProvider>);
  await screen.findByText('Deploy token', { selector: 'span' });
  fireEvent.change(screen.getByLabelText('Kredensial'), { target: { value: 'secret-1' } });
  fireEvent.change(screen.getByLabelText('Proyek'), { target: { value: 'project-1' } });
  const serviceSelect = screen.getByLabelText('Layanan yang berhenti') as HTMLSelectElement;
  expect(await within(serviceSelect).findByRole('option', { name: 'api' })).toBeTruthy();
  fireEvent.change(serviceSelect, { target: { value: 'api' } });
  await waitFor(() => expect(serviceSelect.value).toBe('api'));
  fireEvent.change(screen.getByLabelText('Kunci lingkungan'), { target: { value: 'DEPLOY_TOKEN' } });
  fireEvent.click(screen.getByRole('button', { name: 'Izinkan dan hubungkan' }));
  await waitFor(() => expect(BindVaultSecret).toHaveBeenCalledWith('secret-1', { projectID: 'project-1', serviceID: 'api', envKey: 'DEPLOY_TOKEN' }));
});

it.each([
  ['id', 'Belum ada kredensial.'],
  ['en', 'No credentials saved.'],
] as const)('shows the empty credential message in %s', async (language, emptyMessage) => {
  localStorage.setItem('lc-lang', language);
  vi.mocked(ListVaultSecrets).mockResolvedValue([]);
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[]} onSelect={() => {}} /></LangProvider>);
  expect(await screen.findByText(emptyMessage)).toBeTruthy();
});

it.each([
  ['id', 'Pemberitahuan', 'Deploy credential failed (3 kali)'],
  ['en', 'Notifications', 'Deploy credential failed (3 times)'],
] as const)('shows repeated alerts in %s', async (language, heading, repeatedMessage) => {
  localStorage.setItem('lc-lang', language);
  vi.mocked(ListNotifications).mockResolvedValue([{
    id: 'alert-1', projectID: 'project-1', kind: 'vault', message: 'Deploy credential failed', timestamp: 1, count: 3, read: false,
  } as never]);
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[]} onSelect={() => {}} /></LangProvider>);
  expect(await screen.findByRole('heading', { name: heading })).toBeTruthy();
  expect(screen.getByText(repeatedMessage)).toBeTruthy();
});
