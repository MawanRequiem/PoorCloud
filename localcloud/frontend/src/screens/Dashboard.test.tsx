import { StrictMode } from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import App from '../App';
import { FrontendConnection } from '../components/FrontendConnection';
import { LangProvider } from '../i18n';
import type { ProjectState } from '../types';
import { BringOnline, ConsumeLoginLaunch, SetLoginEnabled, ListProjects, ConnectFrontend, SyncFrontendDeployment } from '../../wailsjs/go/main/App';

const events = new Map<string, (data: unknown) => void>();
vi.mock('../../wailsjs/runtime/runtime', () => ({
  EventsOn: (name: string, cb: (data: unknown) => void) => {
    events.set(name, cb);
    return () => events.delete(name);
  },
}));
vi.mock('../../wailsjs/go/main/App', () => ({
  ListProjects: vi.fn(), BringOnline: vi.fn(), ConsumeLoginLaunch: vi.fn(),
  LoginEnabled: vi.fn(async () => false), SetLoginEnabled: vi.fn(async () => {}),
  ListConnections: vi.fn(async () => [{ provider: 'vercel', connectionID: 'v' }]),
  ConnectFrontend: vi.fn(async () => {}), SyncFrontendDeployment: vi.fn(async () => ({status:'READY'})),
}));
vi.mock('../components/Sidebar', () => ({ Sidebar: () => null }));
vi.mock('../components/AddProjectModal', () => ({ AddProjectModal: () => null }));
vi.mock('../components/EditRunModal', () => ({ EditRunModal: () => null }));

const api = { projectID: 'a', name: 'API', status: 'stopped', framework: 'unknown',
  config: { publishing: {mode: 'temporary'}, frontend: { connectionID:'v', projectID:'prj_1', target:'production', envKey:'API_URL' } },
} as unknown as ProjectState;
const projects = [api, {...api, projectID:'b', name:'Web'}];
const view = <StrictMode><LangProvider><App /></LangProvider></StrictMode>;

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  localStorage.setItem('lc-lang', 'en');
  vi.mocked(ListProjects).mockResolvedValue(projects as any);
  vi.mocked(ConsumeLoginLaunch).mockResolvedValue(false);
  vi.mocked(BringOnline).mockResolvedValue({ a: '' });
});

it('remembers selection, reports failures and receives per-project updates', async () => {
  vi.mocked(BringOnline).mockResolvedValue({a:'', b:'Port busy'});
  render(view);
  fireEvent.click(await screen.findByRole('checkbox', {name:/Select API/}));
  fireEvent.click(screen.getByRole('checkbox', {name:/Select Web/}));
  expect(localStorage.getItem('lc-recovery-projects')).toBe('["a","b"]');
  fireEvent.click(screen.getByRole('checkbox', {name:/desktop login/i}));
  await waitFor(() => expect(SetLoginEnabled).toHaveBeenCalledWith(true));
  expect(BringOnline).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', {name:/Bring online/}));
  expect(await screen.findByText(/Port busy/)).toBeTruthy();
  expect(BringOnline).toHaveBeenCalledWith(['a','b']);
  act(() => events.get('recovery-status')!({projectID:'a',message:'Tunnel verified',error:false}));
  expect(screen.getByText(/Tunnel verified/)).toBeTruthy();
});

it('waits for the registry before consuming login, filtering saved IDs and starting once', async () => {
  localStorage.setItem('lc-recovery-projects', '["gone","a","a"]');
  vi.mocked(ConsumeLoginLaunch).mockResolvedValue(true);
  render(view);
  expect(ConsumeLoginLaunch).not.toHaveBeenCalled();
  await waitFor(() => expect(BringOnline).toHaveBeenCalledWith(['a']));
  expect(ConsumeLoginLaunch).toHaveBeenCalledTimes(1);
  expect(BringOnline).toHaveBeenCalledTimes(1);
  expect(localStorage.getItem('lc-recovery-projects')).toBe('["a"]');
});

it('disables automatic deployments without starting a stopped service or deploying', async () => {
  const project = {...api, config: {...api.config, frontend: {...api.config?.frontend, autoSync:true}}} as ProjectState;
  render(<LangProvider><FrontendConnection project={project} onClose={vi.fn()} onUpdated={vi.fn()} /></LangProvider>);
  fireEvent.click(await screen.findByRole('checkbox', {name:/Automatically/}));
  fireEvent.click(screen.getByRole('button', {name:/Disable automatic deployment/}));
  await waitFor(() => expect(ConnectFrontend).toHaveBeenCalledWith('a', {...api.config?.frontend, autoSync:false}));
  expect(SyncFrontendDeployment).not.toHaveBeenCalled();
});

it('requires explicit opt-in for automatic production deployments', async () => {
  const project = {...api, healthStatus:'healthy', tunnelStatus:'CONNECTED', publishingStatus:'connected', tunnelURL:'https://demo.trycloudflare.com'};
  render(<LangProvider><FrontendConnection project={project} onClose={vi.fn()} onUpdated={vi.fn()} /></LangProvider>);
  const toggle = await screen.findByRole('checkbox', {name:/Automatically/});
  expect((toggle as HTMLInputElement).checked).toBe(false);
  fireEvent.click(toggle);
  expect(screen.getByText(/live production/i)).toBeTruthy();
  fireEvent.click(screen.getByRole('button', {name:'Update URL & Deploy'}));
  await waitFor(() => expect(ConnectFrontend).toHaveBeenCalledWith('a', expect.objectContaining({autoSync:true})));
  expect(SyncFrontendDeployment).toHaveBeenCalledWith('a');
});
