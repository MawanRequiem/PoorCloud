import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ThemeProvider } from '../theme';
import { LangProvider } from '../i18n';
import { Settings } from './Settings';
import { core } from '../../wailsjs/go/models';
import { CancelOperation, CheckUpdates, ConnectProvider, DisconnectProvider, DownloadUpdate, GetOperation, InstallConnectorOperation, InstallDownloadedUpdate, ListConnections, LoadConfig, SaveConfig } from '../../wailsjs/go/main/App';
import { BrowserOpenURL } from '../../wailsjs/runtime/runtime';

vi.mock('../../wailsjs/go/main/App',()=>({
 GetSystemInfo:vi.fn().mockResolvedValue({os:'windows',totalRamMB:8192,cpuCores:8,appVersion:'v1.0.0'}),
 CheckUpdates:vi.fn(), DownloadUpdate:vi.fn().mockResolvedValue('C:/updates/poorcloud.exe'), InstallDownloadedUpdate:vi.fn().mockResolvedValue(undefined),
 LoadConfig:vi.fn(async () => ({revision:1})), SaveConfig:vi.fn().mockResolvedValue(undefined),
 ListConnections:vi.fn().mockResolvedValue([]), ConnectProvider:vi.fn(), DisconnectProvider:vi.fn(),InstallCloudflared:vi.fn(), DownloadBunPortable:vi.fn(),
 InstallConnectorOperation:vi.fn(), GetOperation:vi.fn(), CancelOperation:vi.fn().mockResolvedValue(undefined),
}));
vi.mock('../../wailsjs/runtime/runtime',()=>({BrowserOpenURL:vi.fn()}));
beforeEach(()=>{sessionStorage.clear();localStorage.clear();localStorage.setItem('lc-lang','en');localStorage.setItem('lc-theme','dark')});

it.each([null, 'unsupported', 'en', 'id'])('uses English unless Indonesian was explicitly saved (%s)', async saved => {
  if (saved === null) localStorage.removeItem('lc-lang');
  else localStorage.setItem('lc-lang', saved);
  render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={() => {}} /></LangProvider></ThemeProvider>);
  const indonesian = saved === 'id';
  expect(screen.getByRole('button', { name: indonesian ? 'Bahasa Indonesia' : 'English' }).getAttribute('aria-pressed')).toBe('true');
  expect(document.documentElement.lang).toBe(indonesian ? 'id' : 'en');
  expect(localStorage.getItem('lc-lang')).toBe(saved);
});

it('saves Indonesian only after confirmation and keeps it across launches', async () => {
  localStorage.removeItem('lc-lang');
  const view = <ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={() => {}} /></LangProvider></ThemeProvider>;
  const first = render(view);
  fireEvent.click(screen.getByRole('button', { name: 'Bahasa Indonesia' }));
  expect(document.documentElement.lang).toBe('en');
  fireEvent.click(screen.getByRole('button', { name: /save changes/i }));
  await waitFor(() => expect(document.documentElement.lang).toBe('id'));
  first.unmount();
  render(view);
  expect(screen.getByRole('button', { name: 'Bahasa Indonesia' }).getAttribute('aria-pressed')).toBe('true');
  expect(localStorage.getItem('lc-lang')).toBe('id');
});

it('keeps installation cancellable and recovers its operation after remount', async()=>{
 vi.mocked(InstallConnectorOperation).mockResolvedValue({id:'install1'} as Awaited<ReturnType<typeof InstallConnectorOperation>>);
 vi.mocked(GetOperation).mockResolvedValue({id:'install1',kind:'connector-install',status:'running'} as Awaited<ReturnType<typeof GetOperation>>);
 const view=render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={()=>{}} /></LangProvider></ThemeProvider>);
 fireEvent.click(screen.getByRole('button',{name:/diagnostics|diagnostik/i}));
 fireEvent.click(screen.getByRole('button',{name:'Install / Update cloudflared'}));
 await waitFor(()=>expect(GetOperation).toHaveBeenCalledWith('install1'));
 view.unmount();
 render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={()=>{}} /></LangProvider></ThemeProvider>);
 fireEvent.click(screen.getByRole('button',{name:/diagnostics|diagnostik/i}));
 fireEvent.click(screen.getByRole('button',{name:'Cancel installation'}));
 await waitFor(()=>expect(CancelOperation).toHaveBeenCalledWith('install1'));
});

it('saves the automatic check preference and shows the installed version without a network check', async () => {
 render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={()=>{}} /></LangProvider></ThemeProvider>);
 fireEvent.click(screen.getByRole('button',{name:/diagnostics|diagnostik/i}));
 const option = screen.getByRole('checkbox',{name:'Check for signed updates at startup'});
 expect((option as HTMLInputElement).checked).toBe(true);
 fireEvent.click(option);
 expect(localStorage.getItem('lc-auto-update-check')).toBe('false');
 expect(await screen.findByText('v1.0.0')).toBeTruthy();
});

it('shows discovered signed updates without downloading until approved', async () => {
 const state=core.UpdateState.createFrom({installed:'v1.0.0',manifest:{version:'v1.1.0',assets:[{name:'poorcloud-installer.exe',sha256:'0'.repeat(64),size:10}]},packageManaged:false});
 const view = render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={()=>{}} discoveredUpdate={core.UpdateState.createFrom({...state,packageManaged:true})} /></LangProvider></ThemeProvider>);
 fireEvent.click(screen.getByRole('button',{name:/diagnostics|diagnostik/i}));
 expect(await screen.findByText('Install updates through your Linux package manager.')).toBeTruthy();
 expect(screen.queryByRole('button',{name:'Download poorcloud-installer.exe'})).toBeNull();
 view.rerender(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={()=>{}} discoveredUpdate={state} /></LangProvider></ThemeProvider>);
 const download = await screen.findByRole('button',{name:'Download poorcloud-installer.exe'});
 expect(DownloadUpdate).not.toHaveBeenCalled();
 fireEvent.click(download);
 await waitFor(()=>expect(DownloadUpdate).toHaveBeenCalledWith('v1.1.0','poorcloud-installer.exe'));
 expect(await screen.findByText(/Verified download: C:\/updates\/poorcloud.exe/)).toBeTruthy();
 expect(InstallDownloadedUpdate).not.toHaveBeenCalled();
 fireEvent.click(await screen.findByRole('button',{name:'Install verified update'}));
 await waitFor(()=>expect(InstallDownloadedUpdate).toHaveBeenCalledWith('v1.1.0','poorcloud-installer.exe'));
});

it('saves host protection independently of per-service defaults', async () => {
 render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={()=>{}} /></LangProvider></ThemeProvider>);
 fireEvent.click(screen.getByRole('button', {name:/defaults/i}));
 fireEvent.change(await screen.findByLabelText('If projects exceed available CPU or RAM'), {target:{value:'strict'}});
 fireEvent.change(screen.getByLabelText('RAM excluded from project limits (MB)'), {target:{value:'512'}});
 fireEvent.click(screen.getByRole('button', {name:'Save resource limits'}));
 await waitFor(() => expect(SaveConfig).toHaveBeenCalledWith({revision:1, hostProtection:{mode:'strict',cpuHeadroom:0,memoryHeadroomMB:512,cpuWarningPercent:0,memoryWarningPercent:0}}));
 await waitFor(() => expect((screen.getByRole('button', {name:'Save resource limits'}) as HTMLButtonElement).disabled).toBe(true));
});

it.each([
  ['en', 'Saved. Restart or rebuild opted-in services to use the changes.'],
  ['id', 'Tersimpan. Mulai ulang atau bangun ulang layanan yang memilih untuk menggunakan perubahan ini.'],
])('shows %s global environment save feedback', async (language, message) => {
  localStorage.setItem('lc-lang', language);
  const config = core.AppConfig.createFrom({ revision: 1 });
  vi.mocked(LoadConfig).mockResolvedValue(config);
  render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={() => {}} /></LangProvider></ThemeProvider>);
  fireEvent.click(screen.getByRole('button', { name: /diagnostics|diagnostik/i }));
  fireEvent.change(await screen.findByLabelText(language === 'id' ? 'Variabel global (NAME=value)' : 'Global variables (NAME=value)'), { target: { value: 'APP_MODE=test' } });
  fireEvent.click(screen.getByRole('button', { name: language === 'id' ? 'Simpan variabel global' : 'Save global variables' }));
  expect(await screen.findByText(message)).toBeTruthy();
expect(SaveConfig).toHaveBeenCalledWith(expect.objectContaining({ revision: 1, environment: { APP_MODE: 'test' } }));
});

it.each([
  ['en', 'Log retention saved.'],
  ['id', 'Retensi log tersimpan.'],
])('shows %s retention save feedback', async (language, message) => {
  localStorage.setItem('lc-lang', language);
  const config = core.AppConfig.createFrom({ revision: 1 });
  vi.mocked(LoadConfig).mockResolvedValue(config);
  render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={() => {}} /></LangProvider></ThemeProvider>);
  fireEvent.click(screen.getByRole('button', { name: /diagnostics|diagnostik/i }));
  fireEvent.click(screen.getByRole('button', { name: language === 'id' ? 'Simpan retensi log' : 'Save log retention' }));
  expect(await screen.findByText(message)).toBeTruthy();
expect(SaveConfig).toHaveBeenCalledWith(expect.objectContaining({ revision: 1, logRetention: { days: 7, projectMB: 100, totalMB: 500 } }));
});

it.each([
  ['en', 'Disconnect this provider credential?'],
  ['id', 'Putuskan kredensial penyedia ini?'],
])('does not disconnect when %s confirmation is declined', async (language, prompt) => {
  localStorage.setItem('lc-lang', language);
  vi.mocked(ListConnections).mockResolvedValue([{ connectionID: 'conn-1', provider: 'vercel', storageMode: 'secure' } as core.ProviderConnection]);
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
  render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={() => {}} /></LangProvider></ThemeProvider>);
  fireEvent.click(screen.getByRole('button', { name: /connections|koneksi/i }));
  fireEvent.click(await screen.findByRole('button', { name: /disconnect|putus koneksi/i }));
  expect(confirm).toHaveBeenCalledWith(prompt);
  expect(DisconnectProvider).not.toHaveBeenCalled();
  confirm.mockRestore();
});

it('disconnects after confirmation', async () => {
  vi.mocked(ListConnections).mockResolvedValue([{ connectionID: 'conn-1', provider: 'vercel', storageMode: 'secure' } as core.ProviderConnection]);
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
  render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={() => {}} /></LangProvider></ThemeProvider>);
  fireEvent.click(screen.getByRole('button', { name: /connections/i }));
  fireEvent.click(await screen.findByRole('button', { name: /disconnect|putus koneksi/i }));
  await waitFor(() => expect(DisconnectProvider).toHaveBeenCalledWith('conn-1'));
  confirm.mockRestore();
});

it('opens discovered release notes without checking updates', async () => {
  const state = core.UpdateState.createFrom({ installed: 'v1.0.0', manifest: { version: 'v1.2.0', assets: [] }, packageManaged: false });
  render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={() => {}} discoveredUpdate={state} /></LangProvider></ThemeProvider>);
  fireEvent.click(screen.getByRole('button', { name: /diagnostics/i }));
  fireEvent.click(await screen.findByRole('link', { name: 'Read release notes' }));
  expect(BrowserOpenURL).toHaveBeenCalledWith('https://github.com/MawanRequiem/PoorCloud/releases/tag/v1.2.0');
  expect(CheckUpdates).not.toHaveBeenCalled();
});

it('saves a new baseline and discards to that baseline',async()=>{
 render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={()=>{}} /></LangProvider></ThemeProvider>);
 fireEvent.click(screen.getByRole('button',{name:'Light'}));
 expect(localStorage.getItem('lc-theme')).toBe('dark');
 fireEvent.click(screen.getByRole('button',{name:/save changes/i}));
 await waitFor(()=>expect(localStorage.getItem('lc-theme')).toBe('light'));
 expect((screen.getByRole('button',{name:/save changes/i}) as HTMLButtonElement).disabled).toBe(true);
 fireEvent.click(screen.getByRole('button',{name:'Dark'}));
 fireEvent.click(screen.getByRole('button',{name:/discard/i}));
 expect(localStorage.getItem('lc-theme')).toBe('light');
 await waitFor(()=>expect(document.documentElement.dataset.theme).toBe('light'));
});

it('removes an unsaved preview when settings is closed',async()=>{
 const View=({open}:{open:boolean})=><ThemeProvider><LangProvider>{open&&<Settings sidebarOpen={false} onBack={()=>{}} />}</LangProvider></ThemeProvider>;
 const view=render(<View open />);
 fireEvent.click(screen.getByRole('button',{name:'Light'}));
 await waitFor(()=>expect(document.documentElement.dataset.theme).toBe('light'));
 view.rerender(<View open={false}/>);
 await waitFor(()=>expect(document.documentElement.dataset.theme).toBe('dark'));
 expect(localStorage.getItem('lc-theme')).toBe('dark');
});

it('opens Indonesian provider settings without requesting credentials or connecting', async () => {
  localStorage.setItem('lc-lang', 'id');
  render(<ThemeProvider><LangProvider><Settings sidebarOpen={false} onBack={() => {}} /></LangProvider></ThemeProvider>);
  fireEvent.click(screen.getByRole('button', {name:/koneksi/i}));
  fireEvent.click(await screen.findByRole('button', {name:'Hubungkan Provider'}));
  expect(await screen.findByText('Koneksi penyedia baru')).toBeTruthy();
  expect(screen.getByText('Token API')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', {name:'Simpan & Hubungkan'}));
  expect(await screen.findByText('Token tidak boleh kosong')).toBeTruthy();
  expect(ConnectProvider).not.toHaveBeenCalled();
});
