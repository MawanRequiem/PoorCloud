import { StrictMode } from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import App from '../App';
import { Sidebar } from '../components/Sidebar';
import { FrontendConnection } from '../components/FrontendConnection';
import { LangProvider } from '../i18n';
import type { ProjectState } from '../types';
import { core, projects as models, vercel } from '../../wailsjs/go/models';
import { BringOnline, CheckUpdates, ConsumeLoginLaunch, LoadConfig, RecoverProjects, SaveConfig, SetLoginEnabled, ListProjects, ConnectFrontend, SyncFrontendDeployment, ListProjectActivity, PrepareGitDeployment, PrepareVercelDeployment, DeployFrontend, GetProject } from '../../wailsjs/go/main/App';

const events = new Map<string, (data: unknown) => void>();
vi.mock('../../wailsjs/runtime/runtime', () => ({
  EventsOn: (name: string, cb: (data: unknown) => void) => {
    events.set(name, cb);
    return () => events.delete(name);
  },
}));
vi.mock('../../wailsjs/go/main/App', () => ({
  CheckUpdates: vi.fn(async () => ({installed:'dev',packageManaged:false})),
  PrepareGitDeployment: vi.fn(), PrepareLiveLimits: vi.fn(), ScanProject: vi.fn(async()=>({scripts:{}})),
  ListRuntimeCandidates: vi.fn(async()=>[]), ListRuntimeCatalog: vi.fn(async()=>[]),
  GetHostSample: vi.fn(async () => ({ cpuPercent: 0, memoryAvailableMB: 0, timestamp: 1 })),
  GetHostHistory: vi.fn(async () => [{dayStartMS: Date.UTC(2026, 0, 2), cpu:{mean:25,peak:50,coverageMS:60000}, memoryAvailable:{mean:0,peak:0,coverageMS:0}}]),
  GetSystemInfo: vi.fn(async () => ({ cpuCores: 8, totalRamMB: 16384, os: "linux", arch: "amd64" })),
  GetProjectLogs: vi.fn(async () => []), GetServiceLogs: vi.fn(async (_id:string, service:string) => service==='be' ? [{text:'backend only',seq:1,timestamp:1,serviceId:'be'}] : []),
  ListVaultSecrets:vi.fn(async()=>[]),ListNotifications:vi.fn(async()=>[{id:'n',projectID:'a',serviceID:'be',kind:'exit',message:'Crashed',count:1,timestamp:1,read:false}]),
  ListProjectActivity: vi.fn(async () => []),
  ListProjects: vi.fn(), BringOnline: vi.fn(), RecoverProjects: vi.fn(async () => ({})), ConsumeLoginLaunch: vi.fn(),
  LoadConfig: vi.fn(async () => ({})), SaveConfig: vi.fn(async () => {}), CancelRecovery: vi.fn(async () => {}),
  LoginEnabled: vi.fn(async () => false), SetLoginEnabled: vi.fn(async () => {}),
  ListConnections: vi.fn(async () => [{ provider: 'vercel', connectionID: 'v' }]),
  ConnectFrontend: vi.fn(async () => {}), SyncFrontendDeployment: vi.fn(async () => ({status:'READY'})),
  PrepareVercelDeployment: vi.fn(), PrepareVercelStaticDeployment: vi.fn(), DeployFrontend: vi.fn(), GetProject: vi.fn(),
}));
vi.mock('../components/ResourceChart', () => ({ ResourceChart: () => null }));
vi.mock('../components/AddProjectModal', () => ({ AddProjectModal: () => null }));
vi.mock('../components/EditRunModal', () => ({ EditRunModal: () => null }));

const api = { projectID: 'a', name: 'API', status: 'stopped', framework: 'unknown',
  config: { publishing: {mode: 'temporary'}, frontend: { connectionID:'v', projectID:'prj_1', target:'production', envKey:'API_URL' } },
} as unknown as ProjectState;
const projects = [api, {...api, projectID:'b', name:'Web'}];
const view = <StrictMode><LangProvider><App /></LangProvider></StrictMode>;

it('shows aggregate service caps and unknown resource readings without fabricating zero', async () => {
 const paired = models.ProjectState.createFrom({...api, status:'running', processStatus:'running', ramMB:1536, ramAvailable:false, cpuPercent:75, cpuAvailable:true, memoryLimitMB:1536, cpuCores:1.5, services:[], config:models.ProjectConfig.createFrom({...api.config, services:[
  {serviceID:'web',role:'frontend',runtimeKind:'native',memoryMB:1536,cpuCores:1.5},
  {serviceID:'api',role:'backend',runtimeKind:'native',memoryMB:512,cpuCores:0.25},
 ]})});
 vi.mocked(ListProjects).mockResolvedValue([paired]);
 render(view);
 await screen.findByText('75.0%');
 expect(screen.getByText('1.75 core limit')).toBeTruthy();
 expect(screen.getByText('— / 2048 MB')).toBeTruthy();
});

it('deduplicates shared links by daemon and full container ID, then refreshes after consumer removal', async () => {
  const linked = models.ProjectState.createFrom({...api, status:'running', processStatus:'running', ramMB:0, ramAvailable:true, cpuPercent:0, cpuAvailable:true, config:models.ProjectConfig.createFrom({...api.config, dockerLinks:[
    {daemon:'local',containerID:'full-container-id',name:'same daemon'},
    {daemon:'local',containerID:'full-container-id',name:'duplicate link'},
    {daemon:'remote',containerID:'full-container-id',name:'other daemon'},
    {daemon:'',containerID:'full-container-id',name:'missing daemon'},
    {daemon:'local',containerID:'',name:'missing container ID'},
  ], services:[{serviceID:'api',role:'backend',runtimeKind:'native',memoryMB:512,cpuCores:1}]})});
  const consumer = models.ProjectState.createFrom({...api, projectID:'b', name:'Web', config:models.ProjectConfig.createFrom({...api.config, dockerLinks:[
    {daemon:'local',containerID:'full-container-id',name:'shared container'},
  ], services:[{serviceID:'web',role:'frontend',runtimeKind:'native',memoryMB:1024,cpuCores:2}]})});
  const thirdConsumer = models.ProjectState.createFrom({...api, projectID:'c', name:'Worker', config:models.ProjectConfig.createFrom({...api.config, dockerLinks:[
    {daemon:'local',containerID:'full-container-id',name:'duplicate shared reference'},
  ], services:[]})});
  vi.mocked(ListProjects).mockResolvedValue([linked, consumer, thirdConsumer]);
  render(view);
  expect(await screen.findByText('2 linked · 1 shared')).toBeTruthy();
  expect(screen.getByText('Linked containers')).toBeTruthy();
  expect(await screen.findByText('0.0% in use')).toBeTruthy();
  expect(await screen.findByText('0 MB available')).toBeTruthy();
  expect(screen.getByText('1 core limit')).toBeTruthy();
  expect(screen.getByText('2 core limit')).toBeTruthy();
  expect(screen.getByText('0 / 512 MB')).toBeTruthy();
  expect(screen.getByText('— / 1024 MB')).toBeTruthy();

  vi.mocked(ListProjects).mockResolvedValue([linked]);
  act(() => events.get('process-limits')!({}));
  expect(await screen.findByText('2 linked · 0 shared')).toBeTruthy();
  expect(screen.getByText('0.0% in use')).toBeTruthy();
  expect(screen.getByText('0 MB available')).toBeTruthy();
  expect(screen.getByText('1 core limit')).toBeTruthy();
  expect(screen.getByText('0 / 512 MB')).toBeTruthy();
});

it('hides linked container summary when projects have no links', async () => {
  vi.mocked(ListProjects).mockResolvedValue([api as unknown as models.ProjectState]);
  render(view);
  await screen.findByText('Host overview');
  expect(screen.queryByText(/\d+ linked · \d+ shared/)).toBeNull();
});

it('shows Indonesian linked container summary', async () => {
  localStorage.setItem('lc-lang','id');
  const linked = models.ProjectState.createFrom({...api, config:models.ProjectConfig.createFrom({...api.config, dockerLinks:[
    {daemon:'local',containerID:'full-container-id',name:'linked'},
  ]})});
  vi.mocked(ListProjects).mockResolvedValue([linked]);
  render(view);
  expect(await screen.findByText('1 tertaut · 0 dibagikan')).toBeTruthy();
  expect(screen.getByText('Kontainer tertaut')).toBeTruthy();
});
it('sums service allocations only, shows measured zero, and refreshes changed limits', async () => {
 const paired = models.ProjectState.createFrom({...api, status:'running', processStatus:'running', ramMB:0, ramAvailable:true, cpuPercent:0, cpuAvailable:true, config:models.ProjectConfig.createFrom({...api.config, dockerLinks:[{daemon:'local',containerID:'linked',name:'linked'}], services:[
  {serviceID:'api',role:'backend',runtimeKind:'native',memoryMB:1024,cpuCores:2},
  {serviceID:'web',role:'frontend',runtimeKind:'native',memoryMB:512,cpuCores:1},
 ]})});
 const revised = models.ProjectState.createFrom({...paired, config:models.ProjectConfig.createFrom({...paired.config, services:[
  {serviceID:'api',role:'backend',runtimeKind:'native',memoryMB:1024,cpuCores:2},
 ]})});
 vi.mocked(ListProjects).mockResolvedValue([paired]);
 render(view);
 expect(await screen.findByText('0.0%')).toBeTruthy();
 expect(screen.getByText('0 / 1536 MB')).toBeTruthy();
 expect(screen.getByText('3 core limit')).toBeTruthy();
vi.mocked(ListProjects).mockResolvedValue([revised]);
act(() => events.get('process-limits')!({}));
 expect(await screen.findByText('0 / 1024 MB')).toBeTruthy();
 expect(screen.getByText('2 core limit')).toBeTruthy();
});

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(LoadConfig).mockImplementation(async () => core.AppConfig.createFrom({revision: 1}));
  localStorage.clear();
  localStorage.setItem('lc-lang', 'en');
  vi.mocked(ListProjects).mockResolvedValue(projects as unknown as models.ProjectState[]);
  vi.mocked(ConsumeLoginLaunch).mockResolvedValue(false);
  vi.mocked(BringOnline).mockResolvedValue({ a: '' });
});

it('does not contact the update feed at startup when disabled', async () => {
  localStorage.setItem('lc-auto-update-check', 'false');
  render(view);
  await screen.findByText('Host overview');
  expect(CheckUpdates).not.toHaveBeenCalled();
});

it('shows daily history without presenting missing RAM as zero', async () => {
  render(view);
  fireEvent.click(await screen.findByText('Host history'));
  expect(await screen.findByText('25.0% / 50.0%')).toBeTruthy();
  expect(screen.getByText('No RAM reading')).toBeTruthy();
});

it('warns on measured RAM exhaustion without treating idle CPU as unknown', async () => {
  const config = core.AppConfig.createFrom({ hostProtection: {cpuWarningPercent: 80, memoryWarningPercent: 90} });
  vi.mocked(LoadConfig).mockResolvedValue(config);
  render(view);
  expect(await screen.findByText('RAM usage reached 90% warning threshold.')).toBeTruthy();
  expect(screen.queryByText(/CPU usage reached/)).toBeNull();
});

it('starts saved members, reports failures and receives per-project updates', async () => {
  vi.mocked(BringOnline).mockResolvedValue({a:'', b:'Port busy'});
  vi.mocked(LoadConfig).mockResolvedValue(core.AppConfig.createFrom({recovery:{delaySeconds:0, projects:[{projectID:'a',priority:'critical'},{projectID:'b',priority:'normal'}]}}));
  render(view);
  await screen.findByText('2 startup projects');
  fireEvent.click(screen.getByRole('checkbox', {name:/sign in/i}));
  await waitFor(() => expect(SetLoginEnabled).toHaveBeenCalledWith(true));
  expect(BringOnline).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', {name:/Start saved group/}));
  expect(await screen.findByText(/Port busy/)).toBeTruthy();
  expect(BringOnline).toHaveBeenCalledWith(['a','b']);
  act(() => events.get('recovery-status')!({projectID:'a',message:'Tunnel verified',error:false}));
  expect(screen.getByText(/Tunnel verified/)).toBeTruthy();
});

it('saves login membership without changing the manual selection', async () => {
  render(view);
  const priority = await screen.findByRole('combobox', {name:'Startup priority for API'});
  await waitFor(() => expect((priority as HTMLSelectElement).disabled).toBe(false));
  fireEvent.change(priority, {target:{value:'critical'}});
  await waitFor(() => expect(SaveConfig).toHaveBeenCalledWith(expect.objectContaining({recovery:{delaySeconds:0,projects:[{projectID:'a',priority:'critical'}]}})));
  expect((screen.getByRole('checkbox', {name:/Select API for batch actions/}) as HTMLInputElement).checked).toBe(false);
});

it('can disable automatic retries without changing login membership', async () => {
  const projects = [{projectID:'a',priority:'critical'}];
  vi.mocked(LoadConfig).mockResolvedValue(core.AppConfig.createFrom({recovery:{delaySeconds:12,projects}}));
  render(view);
  const limit = await screen.findByRole('spinbutton', {name:'Retries per service (0 = off)'});
  expect((limit as HTMLInputElement).value).toBe('3');
  fireEvent.change(limit, {target:{value:'0'}});
  fireEvent.click(screen.getByRole('button', {name:'Save startup settings'}));
  await waitFor(() => expect(SaveConfig).toHaveBeenCalledWith(expect.objectContaining({recovery:expect.objectContaining({delaySeconds:12,projects,retryLimit:0})})));
});

it('waits for the registry before consuming login and starts once', async () => {
  vi.mocked(ConsumeLoginLaunch).mockResolvedValue(true);
  render(view);
  expect(ConsumeLoginLaunch).not.toHaveBeenCalled();
  await waitFor(() => expect(RecoverProjects).toHaveBeenCalledExactlyOnceWith());
  expect(ConsumeLoginLaunch).toHaveBeenCalledTimes(1);
  expect(BringOnline).not.toHaveBeenCalled();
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
  vi.mocked(PrepareVercelDeployment).mockResolvedValue(vercel.DeploymentPreparation.createFrom({
    preparationID:'prep-1', projectID:'a', projectRevision:1, deliveryMode:'git', providerProjectId:'prj_1', providerProjectName:'API',
    target:'production', publicEndpoint:'https://demo.trycloudflare.com', gitSourceSummary:'main · Latest commit', envChanges:[], expiresAt:'2026-12-28T00:00:00Z',
  }));
  vi.mocked(DeployFrontend).mockResolvedValue(vercel.SyncResult.createFrom({deploymentID:'dep-1',deploymentURL:'api.example.com',status:'READY'}));
  vi.mocked(GetProject).mockResolvedValue(models.ProjectState.createFrom({...project, configRevision:2, config:{...project.config, frontend:{...project.config?.frontend, autoSync:true}}}));
  render(<LangProvider><FrontendConnection project={project} onClose={vi.fn()} onUpdated={vi.fn()} /></LangProvider>);
  const toggle = await screen.findByRole('checkbox', {name:/Automatically/});
  expect((toggle as HTMLInputElement).checked).toBe(false);
  fireEvent.click(toggle);
  expect(screen.getByText(/live production/i)).toBeTruthy();
  expect(DeployFrontend).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', {name:'Review deployment'}));
  const review = await screen.findByRole('region', {name:'Deployment review'});
  expect(within(review).getByText('main · Latest commit')).toBeTruthy();
  expect(within(review).queryByText(/Static artifact/)).toBeNull();
  expect(DeployFrontend).not.toHaveBeenCalled();
  expect(ConnectFrontend).toHaveBeenCalledWith('a', expect.objectContaining({autoSync:true}));
  fireEvent.click(within(review).getByRole('button', {name:'Approve and deploy'}));
  fireEvent.click(within(review).getByRole('button', {name:'Approve and deploy'}));
  await waitFor(() => expect(DeployFrontend).toHaveBeenCalledExactlyOnceWith('a','prep-1'));
  expect(SyncFrontendDeployment).not.toHaveBeenCalled();
});

it('expands the service rail and selects its service', () => {
  const select = vi.fn();
  const managed = [{...api,services:[{serviceID:'be',role:'backend',port:8000,status:'running',health:'healthy'}]}] as unknown as models.ProjectState[];
  render(<LangProvider><Sidebar projects={managed as unknown as ProjectState[]} selectedProjectID="a" view="dashboard" open onToggle={() => {}} onSelectProject={select} onAddProject={() => {}} onOpenSettings={() => {}} onOpenInfrastructure={() => {}} onOpenVault={() => {}} onNavigateDashboard={() => {}} /></LangProvider>);
  fireEvent.click(screen.getByRole('button',{name:'Expand services for API'}));
  fireEvent.click(screen.getByRole('button',{name:/API · be · backend · :8000/}));
  expect(select).toHaveBeenCalledWith('a','be');
});

it.each(['pending', 'completed'])('isolates %s Git reviews and running limit edits across project switches', async (state) => {
  const service = {serviceID:'api',role:'backend',port:8000,status:'running',health:'healthy',pid:321,runID:'service-run'};
  const running = {...api,runID:'app-run',processStatus:'running',status:'running',services:[service],config:{...api.config,services:[{...service,cpuCores:1,memoryMB:512}]}};
  vi.mocked(ListProjects).mockResolvedValue([running,{...running,projectID:'b',name:'Second'}] as unknown as models.ProjectState[]);
  const pending = Promise.withResolvers<models.GitUpdate>();
  vi.mocked(PrepareGitDeployment).mockReturnValueOnce(pending.promise);
  render(view);
  fireEvent.click(await screen.findByRole('button',{name:'API'}));
  fireEvent.click(await screen.findByRole('button',{name:'Edit api limits'}));
  fireEvent.click(screen.getByRole('button',{name:'Fetch and review'}));
  const finishReview = () => act(async()=>pending.resolve(models.GitUpdate.createFrom({reviewID:'a-review',projectID:'a',serviceIDs:['api'],current:'old',incoming:'new'})));
  if (state === 'completed') {
    await finishReview();
    expect(screen.getByRole('button',{name:'Approve pull and deploy'})).toBeTruthy();
  }
  fireEvent.click(screen.getByRole('button',{name:/^Second ·/}));
  await screen.findByRole('heading',{name:'Second'});
  if (state === 'pending') await finishReview();
  expect(screen.queryByText('Limits for api')).toBeNull();
  expect(screen.queryByRole('button',{name:'Approve pull and deploy'})).toBeNull();
});

it('expands service rows without changing the saved recovery list', async () => {
  vi.mocked(ListProjects).mockResolvedValue([{...api,services:[{serviceID:'be',role:'backend',port:8000,status:'failed',health:'unhealthy'}]}] as unknown as models.ProjectState[]);
  render(view);
  fireEvent.click(await screen.findByRole('button', {name:/expand API/i}));
  expect(screen.getByRole('button', {name:/backend.*logs/i})).toBeTruthy();
  expect(screen.getByText('8000')).toBeTruthy();
  fireEvent.click(screen.getByRole('checkbox', {name:'Select API for batch actions'}));
  expect(SaveConfig).not.toHaveBeenCalled();
  expect((screen.getByRole('combobox', {name:'Startup priority for API'}) as HTMLSelectElement).value).toBe('');
});

it('opens the affected service logs from a saved alert', async () => {
  vi.mocked(ListProjects).mockResolvedValue([{...api,services:[{serviceID:'be',role:'backend',port:8000,status:'failed',health:'unhealthy'}]}] as unknown as models.ProjectState[]);
  render(view);
  fireEvent.click(await screen.findByRole('button',{name:'Vault & alerts'}));
  fireEvent.click(await screen.findByRole('button',{name:'Open service logs'}));
  expect(await screen.findByRole('combobox',{name:'Log service'})).toHaveProperty('value','be');
  expect(await screen.findByText('backend only')).toBeTruthy();
});

it('keeps service logs pinned when navigating back to the host', async () => {
  vi.mocked(ListProjects).mockResolvedValue([{...api,services:[{serviceID:'be',role:'backend',port:8000,status:'failed',health:'unhealthy'}]}] as unknown as models.ProjectState[]);
  render(view);
  fireEvent.click(await screen.findByRole('button',{name:/expand API/i}));
  fireEvent.click(screen.getByRole('button',{name:/backend.*logs/i}));
  await waitFor(() => expect(screen.getByRole('combobox',{name:'Log service'})).toHaveProperty('value','be'));
  fireEvent.click(screen.getByRole('button',{name:'Pin log source'}));
  fireEvent.click(within(screen.getByRole('navigation', {name: 'PoorCloud'})).getByRole('button',{name:'Overview'}));
  await screen.findByRole('heading',{name:'Host overview'});
  expect(screen.getByRole('combobox',{name:'Log service'})).toHaveProperty('value','be');
  fireEvent.click(screen.getByRole('button',{name:'Pin log source'}));
  expect(screen.queryByRole('combobox',{name:'Log service'})).toBeNull();
  expect(screen.getByText('All projects')).toBeTruthy();
});

it('filters deployment attempts by exact operation and reports partial history failures', async () => {
  vi.mocked(ListProjectActivity).mockResolvedValueOnce([
    {projectID:'a',kind:'git',status:'failed',operationID:'op-1',timestamp:2},
    {projectID:'a',kind:'vercel',status:'succeeded',operationID:'op-10',timestamp:1},
  ]).mockRejectedValueOnce(new Error('unavailable'));
  render(view);
  await screen.findByText('Host overview');
  fireEvent.click(screen.getByRole('tab',{name:'Deployments'}));
  await screen.findAllByText('vercel');
  expect((await screen.findByRole('alert')).textContent).toContain('Some project activity could not load.');
  fireEvent.change(screen.getByRole('combobox',{name:'Operation'}),{target:{value:'op-1'}});
  expect(screen.getByText('git')).toBeTruthy();
  expect(screen.queryByText('vercel')).toBeNull();
});

it('localizes service selection and console tabs', async () => {
  localStorage.setItem('lc-lang','id');
  vi.mocked(ListProjects).mockResolvedValue([{...api,services:[{serviceID:'be',role:'backend',port:8000,status:'failed',health:'unhealthy'}]}] as unknown as models.ProjectState[]);
  render(view);
  fireEvent.click(await screen.findByRole('button',{name:'Tampilkan layanan API'}));
  fireEvent.click(screen.getByRole('button',{name:/API · be · backend/}));
  expect(await screen.findByRole('combobox',{name:'Layanan log'})).toHaveProperty('value','be');
  expect(screen.getByRole('tab',{name:'Peristiwa'})).toBeTruthy();
  expect(screen.getByRole('tab',{name:'Deployment'})).toBeTruthy();
});

it('reports a measured zero instead of treating it as missing', async () => {
  render(view);
  expect(await screen.findByText('0.0% in use')).toBeTruthy();
  expect(screen.getByText('0 MB available')).toBeTruthy();
});
