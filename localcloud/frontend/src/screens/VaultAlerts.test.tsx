import { afterEach, beforeEach, expect, it, vi } from 'vitest';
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

afterEach(() => { vi.restoreAllMocks(); });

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
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining('Deploy token'));
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining('project-1'));
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining('api'));
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining('DEPLOY_TOKEN'));
  expect(RevokeVaultSecret).not.toHaveBeenCalled();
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
  ['id', 'Kredensial', 'Proyek', 'Layanan yang berhenti', 'Kunci lingkungan', 'Izinkan dan hubungkan', 'Tinjau rotasi'],
  ['en', 'Credential', 'Project', 'Stopped service', 'Environment key', 'Authorize and bind', 'Review rotation'],
] as const)('binds second same-name project and credential in %s', async (language, credentialLabel, projectLabel, serviceLabel, keyLabel, authorizeLabel, reviewLabel) => {
  localStorage.setItem('lc-lang', language);
  vi.mocked(ListVaultSecrets).mockResolvedValue([
    projects.VaultItem.createFrom({ id: 'secret-1', name: 'Deploy token', storageMode: 'secure', version: 1, consumers: [] }),
    projects.VaultItem.createFrom({ id: 'secret-2', name: 'Deploy token', storageMode: 'secure', version: 1, consumers: [] }),
  ]);
  const service = { serviceID: 'api' };
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[
    { projectID: 'proj-a', name: 'API', config: { services: [service] } },
    { projectID: 'proj-b', name: 'API', config: { services: [service] } },
  ] as never} onSelect={() => {}} /></LangProvider>);

  await screen.findByText('Deploy token (secret-2)', { selector: 'option' });
  const credentialSelect = screen.getByLabelText(credentialLabel);
  expect(within(credentialSelect).getByRole('option', { name: 'Deploy token (secret-1)' })).toBeTruthy();
  expect(within(credentialSelect).getByRole('option', { name: 'Deploy token (secret-2)' })).toBeTruthy();
  const projectSelect = screen.getByLabelText(projectLabel);
  expect(within(projectSelect).getByRole('option', { name: 'API (proj-a)' })).toBeTruthy();
  expect(within(projectSelect).getByRole('option', { name: 'API (proj-b)' })).toBeTruthy();
  fireEvent.change(credentialSelect, { target: { value: 'secret-2' } });
  fireEvent.change(projectSelect, { target: { value: 'proj-b' } });
  fireEvent.change(screen.getByLabelText(serviceLabel), { target: { value: 'api' } });
  fireEvent.change(screen.getByLabelText(keyLabel), { target: { value: 'DEPLOY_TOKEN' } });
  fireEvent.click(screen.getByRole('button', { name: authorizeLabel }));
  await waitFor(() => expect(BindVaultSecret).toHaveBeenCalledWith('secret-2', { projectID: 'proj-b', serviceID: 'api', envKey: 'DEPLOY_TOKEN' }));
  fireEvent.click(within(screen.getByText('Deploy token (secret-2)', { selector: 'span' }).parentElement!).getByRole('button', { name: reviewLabel }));
  expect(screen.getByRole('heading', { name: language === 'id' ? 'Rotasi Deploy token (secret-2)' : 'Rotate Deploy token (secret-2)' })).toBeTruthy();
});

const duplicateConsumer = { projectID: 'proj-b', serviceID: 'api', envKey: 'DEPLOY_TOKEN' };

it.each([
  ['id', 'Layanan yang diizinkan', 'Cabut', 'Deploy token · API (proj-b) / api / DEPLOY_TOKEN', 'Cabut Deploy token dari API (proj-b) / api / DEPLOY_TOKEN?'],
  ['en', 'Authorized consumers', 'Revoke', 'Deploy token · API (proj-b) / api / DEPLOY_TOKEN', 'Revoke Deploy token from API (proj-b) / api / DEPLOY_TOKEN?'],
] as const)('confirms revocation of the exact same-name consumer in %s', async (language, authorizedLabel, revokeLabel, consumerLabel, prompt) => {
  localStorage.setItem('lc-lang', language);
  const first = { projectID: 'proj-a', serviceID: 'api', envKey: 'DEPLOY_TOKEN' };
  vi.mocked(ListVaultSecrets).mockResolvedValue([projects.VaultItem.createFrom({ id: 'secret-1', name: 'Deploy token', storageMode: 'secure', version: 1, consumers: [first, duplicateConsumer] })]);
  const confirm = vi.spyOn(window, 'confirm');
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[
    { projectID: 'proj-a', name: 'API' }, { projectID: 'proj-b', name: 'API' },
  ] as never} onSelect={() => {}} /></LangProvider>);

  await screen.findByText('Deploy token', { selector: 'span' });
  fireEvent.click(screen.getByText(authorizedLabel));
  const revoke = within(screen.getByText(consumerLabel).parentElement!).getByRole('button', { name: revokeLabel });
  confirm.mockReturnValue(false);
  fireEvent.click(revoke);
  expect(confirm).toHaveBeenCalledWith(prompt);
  expect(RevokeVaultSecret).not.toHaveBeenCalled();
  confirm.mockClear();
  confirm.mockReturnValue(true);
  fireEvent.click(revoke);
  expect(confirm).toHaveBeenCalledWith(prompt);
  await waitFor(() => expect(RevokeVaultSecret).toHaveBeenCalledWith('secret-1', duplicateConsumer));
});

it.each([
  ['id', 'Tinjau rotasi', 'Rotasi Deploy token'],
  ['en', 'Review rotation', 'Rotate Deploy token'],
] as const)('lists same-name consumers distinctly during rotation in %s', async (language, reviewLabel, heading) => {
  localStorage.setItem('lc-lang', language);
  vi.mocked(ListVaultSecrets).mockResolvedValue([projects.VaultItem.createFrom({
    id: 'secret-1', name: 'Deploy token', storageMode: 'secure', version: 1,
    consumers: [
      { projectID: 'proj-a', serviceID: 'api', envKey: 'DEPLOY_TOKEN' },
      duplicateConsumer,
    ],
  })]);
  render(<LangProvider><VaultAlerts sidebarOpen={false} projects={[
    { projectID: 'proj-a', name: 'API' }, { projectID: 'proj-b', name: 'API' },
  ] as never} onSelect={() => {}} /></LangProvider>);

  await screen.findByText('Deploy token', { selector: 'span' });
  fireEvent.click(within(screen.getByText('Deploy token', { selector: 'span' }).parentElement!).getByRole('button', { name: reviewLabel }));
  expect(screen.getByRole('heading', { name: heading })).toBeTruthy();
  expect(screen.getByText('API (proj-a) / api / DEPLOY_TOKEN')).toBeTruthy();
  expect(screen.getByText('API (proj-b) / api / DEPLOY_TOKEN')).toBeTruthy();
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
