import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ProjectDetail } from './ProjectDetail';
import { LangProvider } from '../i18n';
import { core, projects } from '../../wailsjs/go/models';
import type { ProjectState } from '../types';
import { RunURLActions, ReconcileURLAction, ApplyLiveLimits, PrepareLiveLimits, RestartWithLimits, StartService, StopService, UpdateProjectSettings, RemoveProject, GetServiceHistoryWindows, BuildService, GetOperation, CancelOperation, StartPreview, LoadConfig, PrepareGitDeployment, ApplyGitDeployment, PickEnvironmentUpdate, ListProjectActivity, ReviewProjectDocker, SaveProjectDockerReview } from '../../wailsjs/go/main/App';

vi.mock('../../wailsjs/go/main/App',()=>({
 RunURLActions:vi.fn(async()=>[{id:'a',status:'unknown',configRevision:1,endpointGeneration:3}]),ReconcileURLAction:vi.fn().mockResolvedValue(undefined),
 ListProjectActivity:vi.fn().mockResolvedValue([]),ReviewProjectDocker:vi.fn().mockResolvedValue([]),SaveProjectDockerReview:vi.fn().mockResolvedValue(undefined),
 StartService:vi.fn().mockResolvedValue(undefined),StopService:vi.fn().mockResolvedValue(undefined),
 PrepareLiveLimits:vi.fn(async () => ({currentCPUCores:1,currentMemoryMB:512,cpu:'live',memory:'restart'})),
 ApplyLiveLimits:vi.fn().mockResolvedValue(undefined), RestartWithLimits:vi.fn().mockResolvedValue(undefined),
 GetServiceHistoryWindows:vi.fn(async () => core.ServiceHistory.createFrom({fiveMinutes:[{startMS:Date.UTC(2026,0,2),cpu:{coverageMS:1000,mean:125,peak:200},memory:{coverageMS:0,mean:0,peak:0}}],oneHour:[],twentyFourHours:[],sevenDays:[]})),
 GetSystemInfo:vi.fn(async () => ({os:'windows'})),
 LoadConfig:vi.fn(async () => ({environment:{app_mode:'global'}})),
 BuildService:vi.fn().mockResolvedValue({id:'build-1',phase:'queued'}),GetOperation:vi.fn().mockResolvedValue({id:'build-1',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'running',phase:'building'}),CancelOperation:vi.fn().mockResolvedValue(undefined),StartPreview:vi.fn(),
 PrepareGitDeployment:vi.fn(),ApplyGitDeployment:vi.fn(),
 UpdateProjectSettings:vi.fn().mockResolvedValue(undefined),RemoveProject:vi.fn(),PickEnvironmentUpdate:vi.fn(),
 ScanProject:vi.fn().mockResolvedValue({scripts:{dev:'vite'}}),ListConnections:vi.fn().mockResolvedValue([]),
 ListRuntimeCandidates:vi.fn(async()=>[{product:'node',version:'22.0.0',path:'/usr/bin/node',source:'system'}]),
 ListRuntimeCatalog:vi.fn(async()=>[{catalogEntry:{id:'node-20',product:'node',version:'20.18.0'},available:true,installed:true}]),
}));
vi.mock('../../wailsjs/runtime/runtime',()=>({BrowserOpenURL:vi.fn()}));
vi.mock('../components/ResourceChart',()=>({ResourceChart:(props:Record<string,unknown>)=><output data-testid={`chart-${props.type}`} data-limit={props.limit} data-limits-status={props.limitsStatus} /> }));
vi.mock('../components/LogTerminal',()=>({LogTerminal:()=>null}));
vi.mock('../components/FrontendConnection',()=>({FrontendConnection:()=>null}));
const project={projectID:'p1',revision:1,configRevision:1,name:'Fixture',framework:'vite',status:'stopped',processStatus:'stopped',projectPath:'/fixture',port:5173,scriptName:'dev',runtime:'node',memoryLimitMB:512,cpuCores:1,config:{run:{framework:'vite'},publishing:{mode:'off'},health:{path:'/',expectedStatus:200,startupSeconds:45}}} as unknown as ProjectState;
const View=({p,onBack=vi.fn(),onUpdated=vi.fn()}:{p:ProjectState;onBack?:()=>void;onUpdated?:()=>void})=><LangProvider><ProjectDetail project={p} sidebarOpen={false} onBack={onBack} onUpdated={onUpdated} onStart={()=>{}} onStop={()=>{}} /></LangProvider>;
beforeEach(()=>{localStorage.setItem('lc-lang','en');vi.clearAllMocks()});
afterEach(()=>vi.restoreAllMocks());

it('refreshes the project list before leaving after removal', async () => {
 const onBack = vi.fn();
 const onUpdated = vi.fn();
 vi.spyOn(window, 'confirm').mockReturnValue(true);
 vi.mocked(RemoveProject).mockResolvedValue(undefined);
 render(<View p={project} onBack={onBack} onUpdated={onUpdated} />);
 fireEvent.click(screen.getByRole('button', {name:'Settings'}));
 fireEvent.click(await screen.findByRole('button', {name:'Remove project'}));
 await waitFor(() => expect(onUpdated).toHaveBeenCalledTimes(1));
 expect(onBack).toHaveBeenCalledTimes(1);
 expect(onUpdated.mock.invocationCallOrder[0]).toBeLessThan(onBack.mock.invocationCallOrder[0]);
});

it('uses native service totals for chart caps and displays enforcement status', () => {
 const services = [
  {serviceID:'web',runtimeKind:'native',memoryMB:1536,cpuCores:1.5},
  {serviceID:'api',runtimeKind:'native',memoryMB:512,cpuCores:0.25},
 ];
 render(<View p={{...project,runID:'app-run',status:'running',processStatus:'running',limitsStatus:'partial',config:{...project.config,services,dockerLinks:[{daemon:'local',containerID:'linked',name:'linked'}]}} as unknown as ProjectState} />);
 expect(screen.getByTestId('chart-ram').getAttribute('data-limit')).toBe('2048');
 expect(screen.getByTestId('chart-cpu').getAttribute('data-limit')).toBe('175');
 expect(screen.getByTestId('chart-ram').getAttribute('data-limits-status')).toBe('partial');
 expect(screen.getByTestId('chart-cpu').getAttribute('data-limits-status')).toBe('partial');
});

it('uses paired service caps with external Docker links and updates chart limits after rerender', () => {
 const p = (frontendMemoryMB:number, backendMemoryMB:number, frontendCPUCores:number, backendCPUCores:number, limitsStatus:string) => ({
  ...project,
  runID:'app-run',
  status:'running',
  processStatus:'running',
  limitsStatus,
  config:{...project.config,services:[
   {serviceID:'frontend',runtimeKind:'native',memoryMB:frontendMemoryMB,cpuCores:frontendCPUCores},
   {serviceID:'backend',runtimeKind:'docker',memoryMB:backendMemoryMB,cpuCores:backendCPUCores},
  ],dockerLinks:[{daemon:'external',containerID:'linked',name:'linked'}]},
 } as unknown as ProjectState);
 const view = render(<View p={p(1024,512,2,1,'enforced')} />);
 expect(screen.getByTestId('chart-ram').getAttribute('data-limit')).toBe('1536');
 expect(screen.getByTestId('chart-cpu').getAttribute('data-limit')).toBe('300');
 expect(screen.getByTestId('chart-ram').getAttribute('data-limits-status')).toBe('enforced');
 expect(screen.getByTestId('chart-cpu').getAttribute('data-limits-status')).toBe('enforced');

 view.rerender(<View p={p(2048,512,3,1,'partial')} />);
 expect(screen.getByTestId('chart-ram').getAttribute('data-limit')).toBe('2560');
 expect(screen.getByTestId('chart-cpu').getAttribute('data-limit')).toBe('400');
 expect(screen.getByTestId('chart-ram').getAttribute('data-limits-status')).toBe('partial');
 expect(screen.getByTestId('chart-cpu').getAttribute('data-limits-status')).toBe('partial');
});
it('retains legacy chart caps without a service pair', () => {
 render(<View p={{...project,runID:'app-run',status:'running',processStatus:'running',memoryLimitMB:640,cpuCores:1.5,config:{...project.config,services:undefined}} as unknown as ProjectState} />);
 expect(screen.getByTestId('chart-ram').getAttribute('data-limit')).toBe('640');
 expect(screen.getByTestId('chart-cpu').getAttribute('data-limit')).toBe('150');
});
it('loads empty, pending, and populated activity histories through tabs', async () => {
 const {promise,resolve}=Promise.withResolvers<unknown[]>();
 vi.mocked(ListProjectActivity).mockReturnValueOnce(promise as never);
 render(<View p={project}/>);
 fireEvent.click(screen.getByRole('button',{name:'Events'}));
 expect((await screen.findByRole('status')).textContent).toContain('Loading activity');
 expect(ListProjectActivity).toHaveBeenCalledWith('p1','events');
 await act(async()=>resolve([]));
 expect(await screen.findByText('No activity recorded.')).toBeTruthy();
 vi.mocked(ListProjectActivity).mockResolvedValueOnce([{timestamp:Date.UTC(2026,0,2,3,4),serviceID:'api',kind:'deploy',status:'succeeded'}] as never);
 fireEvent.click(screen.getByRole('button',{name:'Deployment history'}));
 expect(await screen.findByText(/api · deploy · succeeded/)).toBeTruthy();
 expect(screen.getByRole('button',{name:'Deployment history'}).getAttribute('aria-pressed')).toBe('true');
 expect(screen.getByText(/2026/).closest('time')?.getAttribute('datetime')).toBe('2026-01-02T03:04:00.000Z');
 expect(ListProjectActivity).toHaveBeenLastCalledWith('p1','deployments');
});

it('edits, adds, changes, and removes URL actions in settings', async () => {
 const p={...project,config:{...project.config,urlActions:[{id:'env-action',kind:'env',path:'/old/.env',key:'OLD_URL'},{id:'hook-action',kind:'webhook',destination:'https://old.example.test/hook'}]}} as unknown as ProjectState;
 render(<View p={p}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByDisplayValue('/old/.env'),{target:{value:'/fixture/.env'}});
 fireEvent.change(screen.getByDisplayValue('OLD_URL'),{target:{value:'PUBLIC_URL'}});
 fireEvent.change(screen.getByDisplayValue('https://old.example.test/hook'),{target:{value:'https://hooks.example.test/deploy'}});
 fireEvent.click(screen.getByRole('button',{name:'Add URL action'}));
 const actionSelects=screen.getAllByRole('combobox');
 fireEvent.change(actionSelects[actionSelects.length-1],{target:{value:'webhook'}});
 fireEvent.change(screen.getAllByLabelText('Webhook HTTPS URL').at(-1)!,{target:{value:'https://hooks.example.test/new'}});
 fireEvent.click(screen.getAllByRole('button',{name:'Remove action'})[0]);
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 expect(vi.mocked(UpdateProjectSettings).mock.calls[0][1].urlActions).toEqual([
  {id:'hook-action',kind:'webhook',destination:'https://hooks.example.test/deploy'},
  expect.objectContaining({kind:'webhook',destination:'https://hooks.example.test/new'}),
 ]);
});

it('reviews Docker mount access and identity without approving implicitly', async () => {
 const service={serviceID:'api',role:'backend',docker:{writableMountSubpaths:['data']}};
 const review=[{serviceID:'api',image:'local/api:latest',argv:['node','server.js'],volumes:[{source:'fixture-data',target:'/app/state',readOnly:false},{source:'fixture-cache',target:'/app/cache',readOnly:true}],bindMounts:[{source:'/fixture/data',target:'/app/data',readOnly:false},{source:'/fixture/config',target:'/app/config',readOnly:true}]}];
 vi.mocked(ReviewProjectDocker).mockResolvedValueOnce(review as never);
 render(<View p={{...project,config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.click(screen.getByRole('button',{name:'Review saved Docker configuration'}));
 expect(await screen.findByText('Host path /fixture/data to /app/data (read/write)')).toBeTruthy();
 expect(screen.getByText('Host path /fixture/config to /app/config (read-only)')).toBeTruthy();
 expect(screen.getByText('Named volume fixture-data to /app/state (read/write)')).toBeTruthy();
 expect(screen.getByText('Named volume fixture-cache to /app/cache (read-only)')).toBeTruthy();
 expect(screen.getAllByText('api',{exact:true}).length).toBeGreaterThan(0);
 expect(screen.getByText('local/api:latest')).toBeTruthy();
 expect(screen.getByText('This container can modify or delete files in writable host paths.')).toBeTruthy();
 expect(screen.getByRole('button',{name:'Approve Docker execution'})).toBeTruthy();
 expect(SaveProjectDockerReview).not.toHaveBeenCalled();
 expect(UpdateProjectSettings).not.toHaveBeenCalled();
 expect(ReviewProjectDocker).toHaveBeenCalledWith('p1',1);
});

it('runs pending URL actions from Indonesian endpoint section',async()=>{
localStorage.setItem('lc-lang','id');
const p={...project,config:{...project.config,urlActions:[{id:'a',kind:'env',key:'API_URL',path:'/fixture/.env'}]}} as ProjectState;
render(<View p={p}/>);
expect(screen.getByRole('heading',{name:'Tindakan endpoint'})).toBeTruthy();
fireEvent.click(screen.getByRole('button',{name:'Jalankan tindakan URL tertunda'}));
await waitFor(()=>expect(RunURLActions).toHaveBeenCalledWith('p1', 1));
});

it('requires a file review before retrying an interrupted environment update',async()=>{
 const p={...project,config:{...project.config,urlActions:[{id:'a',kind:'env',key:'API_URL',path:'/fixture/.env'}]}} as ProjectState;
 render(<View p={p}/>);
 fireEvent.click(screen.getByRole('button',{name:'Run pending URL actions'}));
 fireEvent.click(await screen.findByRole('button',{name:'Verified not updated'}));
 await waitFor(()=>expect(ReconcileURLAction).toHaveBeenCalledWith('p1','a',1,3,false));
 expect(RunURLActions).toHaveBeenCalledTimes(1);
 expect(await screen.findByText(/Run pending actions to retry/)).toBeTruthy();
});

it('retains dirty settings through runtime and external configuration refreshes',async()=>{
 const view=render(<View p={project}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 const input=screen.getAllByRole('spinbutton')[0] as HTMLInputElement;
 fireEvent.change(input,{target:{value:'5180'}});
 view.rerender(<View p={{...project,revision:2,frontendStatus:'syncing'}}/>);
 expect(input.value).toBe('5180');
 view.rerender(<View p={{...project,revision:3,configRevision:2,port:5190}}/>);
 expect(input.value).toBe('5180');
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 expect(vi.mocked(UpdateProjectSettings).mock.calls[0][2]).toBe(1);
});

it('preserves service topology and backend delivery settings when saving',async()=>{
 const config={...project.config,services:[{serviceID:'frontend',role:'frontend'},{serviceID:'backend',role:'backend'}],backendEndpoint:{mode:'local',apiPrefix:'/api'},vercelDelivery:{deliveryMode:'git'}};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 expect((screen.getByLabelText('Port') as HTMLInputElement).disabled).toBe(true);
 const publishing=screen.getByRole('combobox',{name:'Access type'}) as HTMLSelectElement;
 expect(publishing.value).toBe('off');
 fireEvent.change(publishing,{target:{value:'temporary'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 const saved=vi.mocked(UpdateProjectSettings).mock.calls[0][1];
 expect(saved.services).toEqual(config.services);
 expect(saved.backendEndpoint).toEqual(config.backendEndpoint);
 expect(saved.vercelDelivery).toEqual(config.vercelDelivery);
 expect(saved.run).toEqual(config.run);
});

it('updates Docker service limits without inventing a development command', async () => {
 const docker = {serviceID:'api',role:'backend',runtime:'docker',runtimeKind:'docker',port:8080,memoryMB:512,cpuCores:1,health:{path:'/ready',expectedStatus:200,startupSeconds:45},docker:{selectedService:'api',authorizedComposePaths:['compose.yml'],declaredContainerPort:8080,writableMountSubpaths:['/data'],reviewFingerprint:'fingerprint'}};
 const sibling = {serviceID:'web',role:'frontend',runtime:'node',runtimeKind:'native',port:5173,memoryMB:384,cpuCores:0.5,health:{path:'/',expectedStatus:200,startupSeconds:30},devCommand:{executable:'npm',args:['run','dev']}};
 render(<View p={{...project,config:{...project.config,services:[docker,sibling]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('api RAM limit (MB)'),{target:{value:'768'}});
 expect(screen.queryByLabelText('api development command executable')).toBeNull();
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalledWith('p1',expect.objectContaining({services:[{...docker,memoryMB:768},sibling]}),1));
});

it('edits paired service ports, limits, health, and structured commands independently', async () => {
 const backend = {serviceID:'api',role:'backend',runtime:'go',runtimeKind:'native',port:8080,memoryMB:512,cpuCores:1,health:{path:'/api/ready',expectedStatus:200,startupSeconds:45},devCommand:{executable:'go',args:['run','.']}};
 const frontend = {serviceID:'web',role:'frontend',runtime:'node',runtimeKind:'native',port:5173,memoryMB:384,cpuCores:0.5,health:{path:'/',expectedStatus:200,startupSeconds:30},recipe:{id:'node-package',devScript:'dev'}};
 render(<View p={{...project,config:{...project.config,services:[backend,frontend]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('api port'),{target:{value:'8081'}});
 fireEvent.change(screen.getByLabelText('api RAM limit (MB)'),{target:{value:'768'}});
 fireEvent.change(screen.getByLabelText('api health path'),{target:{value:'/ready'}});
 fireEvent.change(screen.getByLabelText('api development command arguments'),{target:{value:'run .\n--tags=dev'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalledWith('p1',expect.objectContaining({services:[
  {...backend,port:8081,memoryMB:768,health:{...backend.health,path:'/ready'},devCommand:{executable:'go',args:['run .','--tags=dev']}},frontend,
 ]}),1));
});

it('saves a production mode change without changing the sibling or publishing target', async () => {
 const frontend = {serviceID:'web',role:'frontend',runtime:'node',runtimeSelection:{source:'managed',catalogID:'node-20'},port:5173,buildCommand:{executable:'npm',args:['run','build']},previewCommand:{executable:'npm',args:['run','start']}};
 const backend = {serviceID:'api',role:'backend',runtime:'go',port:8080};
 const config = {...project.config,services:[backend,frontend],publishing:{mode:'off',target:'api'}};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('web deployment mode'),{target:{value:'command'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalledWith('p1',expect.objectContaining({
   services:[backend,{...frontend,previewKind:'command'}],publishing:expect.objectContaining({target:'api'}),
 }),1));
});

it('saves an explicit runtime version together with single-service run changes', async () => {
 const service = {serviceID:'web',role:'web',runtime:'node',runtimeKind:'native',port:5173,runtimeSelection:{source:'system'}};
 const config = {...project.config,services:[service]};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 await screen.findByRole('option',{name:'Managed Node.js 20.18.0'});
 fireEvent.change(screen.getByLabelText('web runtime version'),{target:{value:'node-20'}});
 expect(screen.getByText('Will use: Managed Node.js 20.18.0')).toBeTruthy();
 fireEvent.change(screen.getByLabelText('Port'),{target:{value:'5180'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalledWith('p1',expect.objectContaining({
   run:expect.objectContaining({port:5180}), services:[{...service,runtimeSelection:{source:'managed',catalogID:'node-20'}}],
 }),1));
});

it('applies only the live CPU change without restarting for a RAM change', async () => {
 const services = [{serviceID:'web',role:'web',status:'running',health:'healthy',port:5173,runID:'service-run',pid:123}];
 const config = {...project.config, services:[{serviceID:'web',cpuCores:1,memoryMB:512}]};
 render(<View p={{...project,runID:'app-run',status:'running',processStatus:'running',services,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Edit web limits'}));
 fireEvent.change(screen.getByLabelText('CPU cores'),{target:{value:'0.5'}});
 fireEvent.change(screen.getByLabelText('RAM (MB)'),{target:{value:'1024'}});
 fireEvent.click(screen.getByRole('button',{name:'Review changes'}));
 fireEvent.click(await screen.findByRole('button',{name:'Apply without restarting'}));
 await waitFor(() => expect(ApplyLiveLimits).toHaveBeenCalledWith({projectID:'p1',serviceID:'web',serviceRunID:'service-run',applicationRunID:'app-run',configRevision:1,cpuCores:0.5,memoryMB:512}));
 expect(RestartWithLimits).not.toHaveBeenCalled();
});

it('shows per-service CPU above one core and labels unavailable RAM in window history', async () => {
 const services = [{serviceID:'api',role:'backend',status:'running',health:'healthy',port:8080}];
 render(<View p={{...project,services} as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'History: api'}));
 const historySection = screen.getByRole('region', { name: 'api service history' });
 const historyRows = await within(historySection).findAllByRole('listitem');
 expect(historyRows[0].textContent).toContain('CPU 125.0% mean · 200.0% peak');
 expect(historyRows[0].textContent).toContain('RAM Unavailable');
 expect(GetServiceHistoryWindows).toHaveBeenCalledWith('p1','api');
 fireEvent.click(within(historySection).getByRole('button',{name:'1 hour'}));
 expect(within(historySection).getByRole('button',{name:'1 hour'}).getAttribute('aria-pressed')).toBe('true');
 expect(screen.getByText('No measured intervals in this range.')).toBeTruthy();
});

it('shows overridden environment sources without exposing credential references', async () => {
 const config = {...project.config,environment:{APP_MODE:'project'},services:[{serviceID:'api',inheritEnvironment:true,envBindings:{APP_MODE:'service'},secretRefs:{DATABASE_URL:'vault:opaque'}}]};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.click(screen.getByRole('button',{name:'Review api variable sources'}));
 expect(await screen.findByText('Service overrides Global, Project')).toBeTruthy();
 expect(screen.getByText('Credential')).toBeTruthy();
 expect(screen.queryByText(/vault:opaque/)).toBeNull();
});

it('edits backend endpoint routing in settings without changing publication', async () => {
 const config = {...project.config,services:[{serviceID:'api',role:'backend',port:8080}],backendEndpoint:{mode:'local',apiPrefix:'/v1',stripPrefix:false}};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 expect(screen.getByLabelText('API endpoint')).toBeTruthy();
 expect((screen.getByLabelText('API endpoint') as HTMLSelectElement).value).toBe('local');
 fireEvent.change(screen.getByLabelText('API prefix'),{target:{value:'/backend'}});
 fireEvent.click(screen.getByLabelText('Strip API prefix'));
 expect(screen.getByText('Public route preview: /backend → backend /')).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalledWith('p1',expect.objectContaining({
  backendEndpoint:expect.objectContaining({mode:'local',apiPrefix:'/backend',stripPrefix:true}),
  publishing:expect.objectContaining({mode:'off'}),
 }),1));
});
it('switches backend routing from external HTTPS to direct tunnel gateway', async () => {
 const config = {...project.config,services:[{serviceID:'api',role:'backend',port:8080}],backendEndpoint:{mode:'local',gatewayMode:'direct',apiPrefix:'/v1',stripPrefix:false}};
 const view=render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('API endpoint'),{target:{value:'external'}});
 fireEvent.change(screen.getByLabelText('External API URL'),{target:{value:'https://api.example.test/v2'}});
 fireEvent.change(screen.getByLabelText('API prefix'),{target:{value:'/v2'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 expect(vi.mocked(UpdateProjectSettings).mock.calls[0][1].backendEndpoint).toEqual(expect.objectContaining({mode:'external',endpointURL:'https://api.example.test/v2',apiPrefix:'/v2'}));
 expect(vi.mocked(UpdateProjectSettings).mock.calls[0][1].publishing).toMatchObject({mode:'off'});
 view.rerender(<View p={{...project,revision:2,configRevision:2,config:{...config,backendEndpoint:{mode:'external',endpointURL:'https://api.example.test/v2',apiPrefix:'/v2',stripPrefix:false}}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('API endpoint'),{target:{value:'tunnel'}});
 fireEvent.change(screen.getByLabelText('Gateway route'),{target:{value:'direct'}});
 expect(screen.getByText('Public route preview: /v2 → backend /v2')).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalledTimes(2));
 expect(vi.mocked(UpdateProjectSettings).mock.calls[1][1].backendEndpoint).toEqual(expect.objectContaining({mode:'tunnel',gatewayMode:'direct',apiPrefix:'/v2'}));
 expect(vi.mocked(UpdateProjectSettings).mock.calls[1][1].publishing).toMatchObject({mode:'off'});
});

it('rejects invalid API prefix and non-HTTPS external URL', async () => {
 const config = {...project.config,services:[{serviceID:'api',role:'backend',port:8080}],backendEndpoint:{mode:'local',gatewayMode:'direct',apiPrefix:'/v1'}};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 const prefix = screen.getByLabelText('API prefix');
 fireEvent.change(screen.getByLabelText('API endpoint'),{target:{value:'external'}});
 const endpoint = screen.getByLabelText('External API URL');
 fireEvent.change(prefix,{target:{value:'invalid prefix'}});
 fireEvent.change(screen.getByLabelText('API endpoint'),{target:{value:'external'}});
 fireEvent.change(endpoint,{target:{value:'http://api.example.test'}});
 vi.mocked(UpdateProjectSettings).mockRejectedValueOnce(new Error('invalid API prefix'));
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalledTimes(1));
 expect(await screen.findByRole('alert')).toBeTruthy();
 expect((prefix as HTMLInputElement).value).toBe('invalid prefix');
 expect((endpoint as HTMLInputElement).value).toBe('http://api.example.test');
 fireEvent.change(prefix,{target:{value:'/v1'}});
 vi.mocked(UpdateProjectSettings).mockRejectedValueOnce(new Error('external URL must use HTTPS'));
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalledTimes(2));
 expect(await screen.findByRole('alert')).toBeTruthy();
 expect((endpoint as HTMLInputElement).value).toBe('http://api.example.test');
});

it('discards unsaved backend endpoint settings', async () => {
 const config = {...project.config,services:[{serviceID:'api',role:'backend',port:8080}],backendEndpoint:{mode:'local',gatewayMode:'direct',apiPrefix:'/v1'}};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('API prefix'),{target:{value:'/discard-me'}});
 fireEvent.change(screen.getByLabelText('API endpoint'),{target:{value:'external'}});
 fireEvent.change(screen.getByLabelText('External API URL'),{target:{value:'https://discard.example.test'}});
 fireEvent.click(screen.getByRole('button',{name:'Discard changes'}));
 expect((screen.getByLabelText('API endpoint') as HTMLSelectElement).value).toBe('local');
 expect((screen.getByLabelText('API prefix') as HTMLInputElement).value).toBe('/v1');
 expect(UpdateProjectSettings).not.toHaveBeenCalled();
});
it('restores only the matching project service build after remount', async () => {
 vi.mocked(GetOperation).mockImplementation(async (id: string) => ({id,kind:'service-build',projectID:'p1',serviceID:'frontend',status:'running',phase:'building'} as never));
 vi.mocked(BuildService).mockResolvedValue({id:'build-remount',phase:'queued'} as never);
 const service={serviceID:'frontend',role:'frontend',previewKind:'static',status:'stopped',health:'unknown',port:5173};
 const {unmount}=render(<View p={{...project,services:[service],config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Build'}));
 await waitFor(()=>expect(BuildService).toHaveBeenCalled());
 unmount();
 const other={...project,projectID:'p2'} as ProjectState;
 const isolated=render(<View p={{...other,services:[service],config:{...other.config,services:[service]}} as unknown as ProjectState}/>);
 expect(screen.queryByRole('button',{name:'Cancel build'})).toBeNull();
 isolated.unmount();
 const restored=render(<View p={{...project,services:[service],config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
 await waitFor(()=>expect(screen.getByRole('button',{name:'Cancel build'})).toBeTruthy());
 fireEvent.click(screen.getByRole('button',{name:'Cancel build'}));
 expect(CancelOperation).toHaveBeenCalledWith('build-remount');
 vi.mocked(GetOperation).mockResolvedValue({id:'build-remount',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'failed',phase:'failed'} as never);
 await waitFor(()=>expect(screen.queryByRole('button',{name:'Cancel build'})).toBeNull());
 expect(screen.getByRole('button',{name:'Build'})).toBeTruthy();
 restored.unmount();
});

it.each([
  ['wrong service identity', {id:'build-remount',kind:'service-build',projectID:'p1',serviceID:'other',status:'running',phase:'building'}],
  ['terminal status', {id:'build-remount',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'failed',phase:'failed'}],
  ['rejected GetOperation', null],
])('restores Build control after remount when operation is invalid: %s', async (_case, operation) => {
  vi.mocked(GetOperation).mockImplementation(async (id: string) => {
    if (operation === null) throw new Error('operation unavailable');
    return operation as never;
  });
  vi.mocked(BuildService).mockResolvedValue({id:'build-remount',phase:'queued'} as never);
  const service={serviceID:'frontend',role:'frontend',previewKind:'static',status:'stopped',health:'unknown',port:5173};
  const props={...project,services:[service],config:{...project.config,services:[service]}} as unknown as ProjectState;
  const initial=render(<View p={props}/>);
  fireEvent.click(screen.getByRole('button',{name:'Build'}));
  await waitFor(()=>expect(BuildService).toHaveBeenCalledWith('p1','frontend',project.configRevision));
  initial.unmount();

  render(<View p={props}/>);
  await waitFor(()=>expect(screen.getByRole('button',{name:'Build'})).toBeTruthy());
  expect(screen.queryByRole('button',{name:'Cancel build'})).toBeNull();
  expect(CancelOperation).not.toHaveBeenCalled();
});
it('applies a successful static build only after explicit confirmation and allows retry after rejection', async () => {
 const service={serviceID:'frontend',role:'frontend',previewKind:'static',runtimeMode:'static',status:'running',health:'healthy',port:5173,runID:'frontend-run',pid:123,artifact:{path:'/fixture/dist',createdAt:'2025-01-01T00:00:00.000Z'}};
 const props={...project,services:[service],config:{...project.config,services:[service]}} as unknown as ProjectState;
 vi.mocked(BuildService).mockResolvedValueOnce({id:'build-static',phase:'queued'} as never);
 vi.mocked(GetOperation).mockResolvedValueOnce({id:'build-static',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'succeeded',phase:'complete'} as never);
 vi.mocked(StartPreview).mockRejectedValueOnce(new Error('preview activation failed')).mockResolvedValueOnce(projects.PreviewState.createFrom({projectID:'p1',serviceID:'frontend',url:'http://localhost:5173',runtimeMode:'static'}));
 render(<View p={props}/>);
 fireEvent.click(screen.getByRole('button',{name:/Build/}));
 await waitFor(()=>expect(GetOperation).toHaveBeenCalledWith('build-static'));
 const applyBuild=screen.getByRole('button',{name:/^Apply build\b/});
 expect(applyBuild).toBeTruthy();
 expect((applyBuild as HTMLButtonElement).disabled).toBe(false);
 expect(StartPreview).not.toHaveBeenCalled();
 expect(BuildService).toHaveBeenCalledTimes(1);
 expect(screen.getByRole('button',{name:'Stop frontend'})).toBeTruthy();
 expect(StopService).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button',{name:/^Apply build\b/}));
 await waitFor(()=>expect(screen.getByText(/preview activation failed/)).toBeTruthy());
 expect(StartPreview).toHaveBeenCalledTimes(1);
 expect(StartPreview).toHaveBeenLastCalledWith('p1','frontend',project.configRevision);
 expect(BuildService).toHaveBeenCalledTimes(1);
 expect((screen.getByRole('button',{name:/^Apply build\b/}) as HTMLButtonElement).disabled).toBe(false);
 fireEvent.click(screen.getByRole('button',{name:/^Apply build\b/}));
 await waitFor(()=>expect(StartPreview).toHaveBeenCalledTimes(2));
 expect(StartPreview).toHaveBeenLastCalledWith('p1','frontend',project.configRevision);
 expect(BuildService).toHaveBeenCalledTimes(1);
 expect(screen.getByRole('button',{name:'Stop frontend'})).toBeTruthy();
 expect(StopService).not.toHaveBeenCalled();
});

it('disables Apply for a paired static frontend while its backend is unavailable', async () => {
 const frontend={serviceID:'frontend',role:'frontend',previewKind:'static',runtimeMode:'static',status:'running',health:'healthy',port:5173,runID:'frontend-run',artifact:{path:'/fixture/dist',createdAt:'2025-01-01T00:00:00.000Z'}};
 const backend={serviceID:'backend',role:'backend',runtimeMode:'command',status:'stopped',health:'unknown',port:8080,devCommand:{executable:'go',args:['run','.']}};
 const props={...project,services:[frontend,backend],config:{...project.config,services:[frontend,backend]}} as unknown as ProjectState;
 vi.mocked(BuildService).mockResolvedValueOnce({id:'build-paired',phase:'queued'} as never);
 vi.mocked(GetOperation).mockResolvedValueOnce({id:'build-paired',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'succeeded',phase:'complete'} as never);

 render(<View p={props}/>);

 fireEvent.click(screen.getByRole('button',{name:/^Build ·/}));
 await waitFor(()=>expect(GetOperation).toHaveBeenCalledWith('build-paired'));
 expect((screen.getByRole('button',{name:/^Apply build\b/}) as HTMLButtonElement).disabled).toBe(true);
 expect(StartPreview).not.toHaveBeenCalled();
});

it.each([
 ['non-static running service', {previewKind:'command',runtimeMode:'command',status:'running'}],
 ['stopped static service', {previewKind:'static',runtimeMode:'static',status:'stopped'}],
])('does not offer Apply build or activate a %s', async (_case, state) => {
 const service={serviceID:'frontend',role:'frontend',previewKind:state.previewKind,runtimeMode:state.runtimeMode,status:state.status,health:'healthy',port:5173,artifact:{path:'/fixture/dist',createdAt:'2025-01-01T00:00:00.000Z'}};
 const props={...project,services:[service],config:{...project.config,services:[service]}} as unknown as ProjectState;
 vi.mocked(BuildService).mockResolvedValueOnce({id:'build-ineligible',phase:'queued'} as never);
 vi.mocked(GetOperation).mockResolvedValueOnce({id:'build-ineligible',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'succeeded',phase:'complete'} as never);
 render(<View p={props}/>);
 fireEvent.click(screen.getByRole('button',{name:/Build/}));
 await waitFor(()=>expect(GetOperation).toHaveBeenCalledWith('build-ineligible'));
 expect(screen.queryByRole('button',{name:/^Apply build\b/})).toBeNull();
 expect(StartPreview).not.toHaveBeenCalled();
});

it('keeps long builds cancellable across delayed remounts and clears them at completion',async()=>{
 vi.useFakeTimers();
 try {
  const {promise,resolve}=Promise.withResolvers<{id:string;phase:string}>();
  vi.mocked(BuildService).mockReturnValue(promise as never);
  vi.mocked(GetOperation).mockResolvedValue({id:'build-exact',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'running',phase:'building'} as never);
  const service={serviceID:'frontend',role:'frontend',previewKind:'static',status:'running',health:'healthy',port:5173,runID:'frontend-run',pid:123,artifact:{path:'/fixture/dist',createdAt:'2025-01-01T00:00:00.000Z'}};
  const view=render(<View p={{...project,services:[service],config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
  fireEvent.click(screen.getByRole('button',{name:/^Build ·/}));
  expect(BuildService).toHaveBeenCalledWith('p1','frontend',project.configRevision);
  view.unmount();
  const other={...project,projectID:'p2'} as ProjectState;
  const isolated=render(<View p={{...other,services:[service],config:{...other.config,services:[service]}} as unknown as ProjectState}/>);
  expect(screen.queryByRole('button',{name:'Cancel build'})).toBeNull();
  isolated.unmount();
  render(<View p={{...project,services:[service],config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
  await act(async()=>{ resolve({id:'build-exact',phase:'queued'}); await promise; await Promise.resolve(); });
  expect(screen.getByRole('button',{name:'Cancel build'})).toBeTruthy();
  expect(BuildService).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByRole('button',{name:'Cancel build'}));
  expect(CancelOperation).toHaveBeenCalledWith('build-exact');
  vi.mocked(GetOperation).mockResolvedValueOnce({id:'build-exact',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'running',phase:'building'} as never).mockResolvedValueOnce({id:'build-exact',kind:'service-build',projectID:'p1',serviceID:'frontend',status:'failed',phase:'failed',message:'compile error'} as never);
  await act(async()=>{await vi.advanceTimersByTimeAsync(100); await Promise.resolve();});
  await act(async()=>{await vi.advanceTimersByTimeAsync(100); await Promise.resolve();});
  expect(screen.getByText(/Static build failed; the previous preview remains active/)).toBeTruthy();
  expect(screen.getByText(/Build ·/)).toBeTruthy();
  expect(screen.queryByRole('button',{name:'Cancel build'})).toBeNull();
  expect(vi.getTimerCount()).toBe(0);
  view.unmount();
  const fresh=render(<View p={{...project,services:[service],config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
  expect(screen.queryByRole('button',{name:'Cancel build'})).toBeNull();
  fresh.unmount();
 } finally { vi.useRealTimers(); }
});

it('limits saved-file updates to unprotected saved service keys in the actual control', () => {
 const service = {serviceID:'api',role:'backend',envBindings:{MODE:'saved',PROJECT_KEY:'saved',DATABASE_URL:'saved',API_URL:'saved',PORT:'8080',HOST:'0.0.0.0',VERCEL_TOKEN:'saved',MANAGED:'saved',FRONTEND_KEY:'saved'},secretRefs:{DATABASE_URL:'vault:private'}};
 const config = {...project.config,environment:{PROJECT_KEY:'project',MANAGED:'project'},frontend:{envKey:'FRONTEND_KEY'},urlActions:[{id:'managed',kind:'set-env',key:'MANAGED'}],backendEndpoint:{mode:'local',apiPrefix:'/api',bindings:[{serviceID:'api',envKey:'API_URL'}]},services:[service]};
 const view = render(<View p={{...project,config,configRevision:42} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 const keySelect = screen.getByRole('combobox',{name:'Saved service variable'}) as HTMLSelectElement;
 expect([...keySelect.options].map(option=>option.value)).toEqual(['','MODE']);
 expect(screen.getByRole('button',{name:'Update selected .env key…'}).hasAttribute('disabled')).toBe(true);
 expect(PickEnvironmentUpdate).not.toHaveBeenCalled();
 view.unmount();
});

it('blocks protected direct environment edits but allows ordinary service variables', async () => {
  const config = {...project.config,environment:{APP_MODE:'stable'},secretRefs:{TOKEN:'vault:project-private'},backendEndpoint:{mode:'local',apiPrefix:'/api',bindings:[{serviceID:'web',envKey:'API_URL'}]},services:[{serviceID:'web',role:'frontend',envBindings:{TOKEN:'vault-value',API_URL:'https://api.example',MODE:'old'},secretRefs:{TOKEN:'vault:private'}}]};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 const projectVariables = screen.getByLabelText('Project variables (NAME=value)');
 fireEvent.change(projectVariables,{target:{value:'API_URL=https://attacker.test\nTOKEN=changed'}});
fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
expect((await screen.findByRole('alert')).textContent).toMatch(/engine-managed or secret/i);
expect((projectVariables as HTMLTextAreaElement).value).toBe('API_URL=https://attacker.test\nTOKEN=changed');
 expect(UpdateProjectSettings).not.toHaveBeenCalled();
 fireEvent.change(projectVariables,{target:{value:'APP_MODE=stable'}});
 const serviceVariables = screen.getByLabelText('web overrides (NAME=value)');
 fireEvent.change(serviceVariables,{target:{value:'TOKEN=changed\napi_url=https://attacker.test\nMODE=new'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 expect((await screen.findByRole('alert')).textContent).toMatch(/engine-managed or secret/i);
 expect(UpdateProjectSettings).not.toHaveBeenCalled();
 fireEvent.change(serviceVariables,{target:{value:'TOKEN=vault-value\nAPI_URL=https://api.example\nMODE=new'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 expect(vi.mocked(UpdateProjectSettings).mock.calls[0][1].services?.find(service=>service.serviceID==='web')?.envBindings).toEqual({TOKEN:'vault-value',API_URL:'https://api.example',MODE:'new'});
});
it('preserves credential references when applying service environment overrides', async () => {
 const service = {serviceID:'api',role:'backend',envBindings:{MODE:'old'},secretRefs:{TOKEN:'vault:private'}};
 render(<View p={{...project,config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.click(screen.getByRole('button',{name:'Review api variable sources'}));
 fireEvent.change(await screen.findByLabelText('Bulk non-secret edits (NAME=value)'),{target:{value:'MODE=new'}});
 fireEvent.click(screen.getByRole('button',{name:'Apply environment edits'}));
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 expect(vi.mocked(UpdateProjectSettings).mock.calls[0][1].services).toEqual([{...service,inheritEnvironment:false,envBindings:{MODE:'new'},secretRefs:{TOKEN:'vault:private'}}]);
});

it('discards a late environment review after project draft edits', async () => {
 const deferredConfig = Promise.withResolvers<{environment: Record<string,string>}>();
 vi.mocked(LoadConfig).mockReturnValueOnce(deferredConfig.promise as never);
 const service = {serviceID:'api',role:'backend',inheritEnvironment:true,envBindings:{MODE:'old'}};
 render(<View p={{...project,config:{...project.config,environment:{MODE:'project'},services:[service]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.click(screen.getByRole('button',{name:'Review api variable sources'}));
 await waitFor(()=>expect(LoadConfig).toHaveBeenCalled());
 fireEvent.change(screen.getByLabelText('Project variables (NAME=value)'),{target:{value:'MODE=draft'}});
 deferredConfig.resolve({environment:{MODE:'global'}});
 await waitFor(()=>expect(screen.queryByLabelText('Environment review')).toBeNull());
 expect(screen.queryByText('MODE')).toBeNull();
});

it('hides inherited rows after disabling service environment inheritance', async () => {
 const service = {serviceID:'api',role:'backend',inheritEnvironment:true,envBindings:{MODE:'local'}};
 render(<View p={{...project,config:{...project.config,environment:{PROJECT_MODE:'project'},services:[service]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.click(screen.getByRole('button',{name:'Review api variable sources'}));
 expect(await screen.findByText('PROJECT_MODE')).toBeTruthy();
 fireEvent.click(screen.getByRole('checkbox',{name:'Inherit global and project variables'}));
 expect(screen.queryByText('PROJECT_MODE')).toBeNull();
 expect(screen.queryByLabelText('Environment review')).toBeNull();
});
it('shows service-specific restart impact after reviewing environment changes', async () => {
const service = {serviceID:'api',role:'backend',envBindings:{MODE:'old'}};
render(<View p={{...project,config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
fireEvent.click(screen.getByRole('button',{name:'Settings'}));
fireEvent.click(screen.getByRole('button',{name:'Review api variable sources'}));
fireEvent.change(await screen.findByLabelText('Bulk non-secret edits (NAME=value)'),{target:{value:'MODE=new'}});
fireEvent.click(screen.getByRole('button',{name:'Apply environment edits'}));
expect(await screen.findByText('Restart api after saving.')).toBeTruthy();
expect(screen.queryByText(/browser endpoint changes require a rebuild/i)).toBeNull();
});

it('keeps inherited project changes masked by a local service override', async () => {

 const service = {serviceID:'api',role:'backend',inheritEnvironment:true,envBindings:{MODE:'local'}};

 render(<View p={{...project,config:{...project.config,environment:{MODE:'project'},services:[service]}} as unknown as ProjectState}/>);

 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('Project variables (NAME=value)'),{target:{value:'MODE=project-draft'}});
 fireEvent.click(screen.getByRole('button',{name:'Review api variable sources'}));
 expect(await screen.findByText('Service overrides Project')).toBeTruthy();
 expect(screen.getByText('MODE')).toBeTruthy();
 expect(await screen.findByText('No environment changes for api.')).toBeTruthy();
 expect(screen.queryByText('Restart api after saving.')).toBeNull();
 expect(screen.queryByText(/browser endpoint changes require a rebuild/i)).toBeNull();
});

it('does not warn about browser rebuild for unrelated environment changes', async () => {
 const frontend = {serviceID:'ui',role:'frontend',inheritEnvironment:true,envBindings:{MODE:'old'}};
 const backend = {serviceID:'api',role:'backend',envBindings:{MODE:'old'}};
 const p = {...project,config:{...project.config,environment:{MODE:'old'},backendEndpoint:{mode:'local',apiPrefix:'/api',bindings:[{consumer:'browser',envKey:'API_URL'}]},services:[frontend,backend]}} as unknown as ProjectState;

 render(<View p={p}/>);

 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.click(screen.getByRole('button',{name:'Review ui variable sources'}));
 fireEvent.change(await screen.findByLabelText('Bulk non-secret edits (NAME=value)'),{target:{value:'UI_HINT=new'}});
 fireEvent.click(screen.getByRole('button',{name:'Apply environment edits'}));
 expect(await screen.findByText('Restart ui after saving.')).toBeTruthy();
 expect(screen.queryByText('Rebuild web after saving.')).toBeNull();
});

it('protects browser-bound frontend keys while allowing backend variables with the same name', async () => {
 const frontend = {serviceID:'ui',role:'frontend',envBindings:{API_URL:'https://api.example.test'}};
 const backend = {serviceID:'api',role:'backend',envBindings:{API_URL:'https://internal.example.test'}};
 const config = {...project.config,backendEndpoint:{mode:'local',apiPrefix:'/api',bindings:[{consumer:'browser',envKey:'API_URL'}]},services:[frontend,backend]};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 const frontendVariables = screen.getByLabelText('ui overrides (NAME=value)');
 fireEvent.change(frontendVariables,{target:{value:'API_URL=https://attacker.test'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 expect((await screen.findByRole('alert')).textContent).toMatch(/engine-managed or secret/i);
 fireEvent.change(frontendVariables,{target:{value:'API_URL=https://api.example.test'}});
 const backendVariables = screen.getByLabelText('api overrides (NAME=value)');
 fireEvent.change(backendVariables,{target:{value:'API_URL=https://backend-new.example.test'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Changes'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 expect(vi.mocked(UpdateProjectSettings).mock.calls[0][1].services?.find(service=>service.serviceID==='api')?.envBindings).toEqual({API_URL:'https://backend-new.example.test'});
});

it('restarts frontend for server-only endpoint route changes', async () => {
 const frontend = {serviceID:'ui',role:'frontend',envBindings:{MODE:'old'}};
 const backend = {serviceID:'api',role:'backend',envBindings:{MODE:'old'}};
 const p = {...project,config:{...project.config,backendEndpoint:{mode:'local',apiPrefix:'/api',bindings:[{consumer:'server',envKey:'SERVER_API_URL'}]},services:[frontend,backend]}} as unknown as ProjectState;
 render(<View p={p}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('API prefix'),{target:{value:'/v2'}});
 fireEvent.click(screen.getByRole('button',{name:'Review ui variable sources'}));
 expect(await screen.findByText('Restart ui after saving.')).toBeTruthy();
 expect(screen.queryByText('Rebuild ui after saving.')).toBeNull();
 expect(screen.queryByText('Restart api after saving.')).toBeNull();
});

it('shows browser endpoint changes require frontend rebuild without backend restart', async () => {
 const frontend = {serviceID:'ui',role:'frontend',inheritEnvironment:true,envBindings:{MODE:'old'}};
 const backend = {serviceID:'api',role:'backend',envBindings:{MODE:'old'}};
 const p = {...project,config:{...project.config,environment:{MODE:'old'},backendEndpoint:{mode:'local',apiPrefix:'/api',bindings:[{consumer:'browser',envKey:'API_URL'}]},services:[frontend,backend]}} as unknown as ProjectState;
 render(<View p={p}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.change(screen.getByLabelText('API endpoint'),{target:{value:'external'}});
 fireEvent.change(screen.getByLabelText('External API URL'),{target:{value:'https://api.example.test/v2'}});
 fireEvent.click(screen.getByRole('button',{name:'Review ui variable sources'}));
 expect(await screen.findByText('Rebuild ui after saving.')).toBeTruthy();
 expect(screen.queryByText('Restart ui after saving.')).toBeNull();
 expect(vi.mocked(UpdateProjectSettings)).not.toHaveBeenCalled();
});

it('reports no environment changes for a service when review is unchanged', async () => {
const service = {serviceID:'api',role:'backend',envBindings:{MODE:'old'}};
render(<View p={{...project,config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
fireEvent.click(screen.getByRole('button',{name:'Settings'}));
fireEvent.click(screen.getByRole('button',{name:'Review api variable sources'}));
expect(await screen.findByText('No environment changes for api.')).toBeTruthy();
});
 it('treats endpoint key casing as a Windows collision in the environment review', async () => {
  const config = {...project.config,backendEndpoint:{mode:'local',apiPrefix:'/api',bindings:[{serviceID:'web',envKey:'API_URL'}]},services:[{serviceID:'web',role:'frontend',envBindings:{api_url:'stale'}}]};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.click(screen.getByRole('checkbox',{name:'Inherit global and project variables'}));
 fireEvent.click(screen.getByRole('button',{name:'Review web variable sources'}));
 expect(await screen.findByText(/Environment edits require settings authorization\./)).toBeTruthy();
 fireEvent.change(await screen.findByLabelText('Bulk non-secret edits (NAME=value)'),{target:{value:'api_url=https://attacker.test'}});
 fireEvent.click(screen.getByRole('button',{name:'Apply environment edits'}));
 expect((await screen.findByRole('alert')).textContent).toMatch(/engine-managed/i);
});

it('does not apply environment edits when settings authorization is unavailable', async () => {
 const services = [{serviceID:'api',role:'backend',envBindings:{MODE:'old'}}];
 render(<View p={{...project,status:'running',processStatus:'running',services,config:{...project.config,services}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 fireEvent.click(screen.getByRole('button',{name:'Review api variable sources'}));
 const edits = await screen.findByLabelText('Bulk non-secret edits (NAME=value)');
 expect((edits as HTMLTextAreaElement).disabled).toBe(true);
 expect(screen.getByRole('button',{name:'Apply environment edits'}).hasAttribute('disabled')).toBe(true);
 expect(UpdateProjectSettings).not.toHaveBeenCalled();
});

it('locks settings while a paired application is partially running',()=>{
 render(<View p={{...project,status:'error',processStatus:'partial'}}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 expect((screen.getByLabelText('Port') as HTMLInputElement).disabled).toBe(true);
 expect(screen.getByRole('button',{name:'Stop to edit'})).toBeTruthy();
});

it('shows Indonesian Git deployment controls without calling providers', () => {
 localStorage.setItem('lc-lang','id');
 const service = {serviceID:'web',role:'frontend'};
 render(<View p={{...project,config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
 expect(screen.getByRole('button',{name:'Ambil dan tinjau'})).toBeTruthy();
 expect(screen.getByLabelText('Remote Git')).toBeTruthy();
 expect(screen.getByLabelText('Cabang')).toBeTruthy();
 expect(screen.getByText('Layanan yang akan di-deploy')).toBeTruthy();
 expect(PrepareGitDeployment).not.toHaveBeenCalled();
 expect(ApplyGitDeployment).not.toHaveBeenCalled();
});

it('reviews incoming Git changes in Indonesian before applying', async () => {
 localStorage.setItem('lc-lang','id');
 const service = {serviceID:'web',role:'frontend'};
 const changeSummary = 'M  src/App.tsx\nA  public/logo.svg';
 const dependencyInstalls = ['web: npm install'];
 vi.mocked(PrepareGitDeployment).mockResolvedValueOnce({reviewID:'review-1',root:'/fixture',branch:'main',current:'abc123',incoming:'def456',changeSummary,dependencyInstalls,serviceIDs:['web']} as never);
 render(<View p={{...project,config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Ambil dan tinjau'}));
 await waitFor(()=>expect(PrepareGitDeployment).toHaveBeenCalledWith('p1',['web'],'main','origin',project.configRevision));
 const summary = await screen.findByRole('textbox',{name:'Perubahan berkas yang masuk'});
 expect((summary as HTMLTextAreaElement).value).toBe(changeSummary);
 expect((summary as HTMLTextAreaElement).readOnly).toBe(true);
 expect(screen.getByText(/Instalasi dependensi dengan skrip siklus hidup dinonaktifkan: web: npm install/)).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'Setujui pull dan deploy'}));
 await waitFor(()=>expect(ApplyGitDeployment).toHaveBeenCalledWith('review-1'));
});

it('deploys the checked-out Git revision in Indonesian after explicit confirmation', async () => {
 localStorage.setItem('lc-lang','id');
 const service = {serviceID:'web',role:'frontend'};
 const changeSummary = 'M  src/checked-out.ts';
 vi.mocked(PrepareGitDeployment).mockResolvedValueOnce({reviewID:'review-checked',root:'/fixture',branch:'main',current:'same-revision',incoming:'same-revision',changeSummary,dependencyInstalls:['web: pnpm install'],serviceIDs:['web']} as never);
 render(<View p={{...project,config:{...project.config,services:[service]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Ambil dan tinjau'}));
 await screen.findByRole('textbox',{name:'Perubahan berkas yang masuk'});
 const confirm = screen.getByRole('button',{name:'Deploy revisi yang sedang diperiksa'});
 expect(confirm).toBeTruthy();
 expect(screen.getByText(/Instalasi dependensi dengan skrip siklus hidup dinonaktifkan: web: pnpm install/)).toBeTruthy();
 expect(ApplyGitDeployment).not.toHaveBeenCalled();
 fireEvent.click(confirm);
 await waitFor(()=>expect(ApplyGitDeployment).toHaveBeenCalledWith('review-checked'));
});


it('retries only the failed frontend in a partial application',async()=>{
 const services=[{serviceID:'backend',role:'backend',status:'running',health:'healthy',port:8080,runID:'be-run'},{serviceID:'frontend',role:'frontend',status:'failed',health:'unhealthy',port:5173,runID:'fe-run'}];
 render(<View p={{...project,status:'error',processStatus:'partial',services} as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Start frontend'}));
 await waitFor(()=>expect(StartService).toHaveBeenCalledWith('p1','frontend'));
 expect(screen.getByRole('button',{name:'Stop'})).toBeTruthy();
});

it('keeps Indonesian service settings in a draft when switching views', async () => {
 localStorage.setItem('lc-lang','id');
 const service={serviceID:'api',role:'backend',runtime:'go',port:8080,cpuCores:1,memoryMB:512,envBindings:{MODE:'saved'}};
 const config={...project.config,services:[service],backendEndpoint:{mode:'local',apiPrefix:'/api'},urlActions:[{id:'route',kind:'env',path:'/fixture/.env',key:'PUBLIC_URL'}]};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Pengaturan'}));
 expect(screen.getByText('Mode penerapan layanan')).toBeTruthy();
 expect(screen.getByText('Perubahan pengaturan membatalkan build tersimpan. Build ulang sebelum menjalankan layanan statis atau produksi.')).toBeTruthy();
 expect(screen.getByText('Perintah khusus')).toBeTruthy();
 expect(screen.getAllByRole('button',{name:'Hubungkan Vercel'})).toHaveLength(1);
 expect(screen.getByText('Tindakan perubahan endpoint')).toBeTruthy();
 expect(screen.getByText('Variabel lingkungan')).toBeTruthy();
 expect(screen.getByRole('button',{name:'Impor .env tanpa rahasia ke draf'})).toBeTruthy();
 const variables=screen.getByLabelText('Variabel proyek (NAME=value)');
 fireEvent.change(variables,{target:{value:'MODE=draft'}});
 fireEvent.click(screen.getByRole('button',{name:'Ringkasan'}));
 expect(UpdateProjectSettings).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button',{name:'Pengaturan'}));
 expect((screen.getByLabelText('Variabel proyek (NAME=value)') as HTMLTextAreaElement).value).toBe('MODE=draft');
 expect(UpdateProjectSettings).not.toHaveBeenCalled();
});

it('reviews Indonesian service CPU limits with accessible controls', async () => {
 localStorage.setItem('lc-lang','id');
 const services=[{serviceID:'api',role:'backend',status:'running',health:'healthy',port:8080,runID:'api-run',pid:123}];
 render(<View p={{...project,runID:'app-run',status:'running',processStatus:'running',services,config:{...project.config,services:[{serviceID:'api',cpuCores:1,memoryMB:512}]}} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Ubah batas api'}));
 expect(screen.getByLabelText('Inti CPU')).toBeTruthy();
 fireEvent.change(screen.getByLabelText('Inti CPU'),{target:{value:'0.5'}});
 fireEvent.click(screen.getByRole('button',{name:'Tinjau perubahan'}));
 expect(await screen.findByRole('button',{name:'Terapkan tanpa memulai ulang'})).toBeTruthy();
 expect(PrepareLiveLimits).toHaveBeenCalledWith({projectID:'p1',serviceID:'api',serviceRunID:'api-run',applicationRunID:'app-run',configRevision:1,cpuCores:0.5,memoryMB:512});
 expect(ApplyLiveLimits).not.toHaveBeenCalled();
 expect(RestartWithLimits).not.toHaveBeenCalled();
 expect(UpdateProjectSettings).not.toHaveBeenCalled();
});
