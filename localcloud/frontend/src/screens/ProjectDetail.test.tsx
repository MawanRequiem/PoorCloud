import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ProjectDetail } from './ProjectDetail';
import { LangProvider } from '../i18n';
import type { ProjectState } from '../types';
import { StartService, UpdateProjectSettings } from '../../wailsjs/go/main/App';

vi.mock('../../wailsjs/go/main/App',()=>({
 StartService:vi.fn().mockResolvedValue(undefined),StopService:vi.fn().mockResolvedValue(undefined),
 UpdateProjectSettings:vi.fn().mockResolvedValue(undefined),RemoveProject:vi.fn(),
 ScanProject:vi.fn().mockResolvedValue({scripts:{dev:'vite'}}),ListConnections:vi.fn().mockResolvedValue([]),
}));
vi.mock('../../wailsjs/runtime/runtime',()=>({BrowserOpenURL:vi.fn()}));
vi.mock('../components/ResourceChart',()=>({ResourceChart:()=>null}));
vi.mock('../components/LogTerminal',()=>({LogTerminal:()=>null}));
vi.mock('../components/FrontendConnection',()=>({FrontendConnection:()=>null}));
const project={projectID:'p1',revision:1,configRevision:1,name:'Fixture',framework:'vite',status:'stopped',processStatus:'stopped',projectPath:'/fixture',port:5173,scriptName:'dev',runtime:'node',memoryLimitMB:512,cpuCores:1,config:{run:{framework:'vite'},publishing:{mode:'off'},health:{path:'/',expectedStatus:200,startupSeconds:45}}} as unknown as ProjectState;
const View=({p}:{p:ProjectState})=><LangProvider><ProjectDetail project={p} sidebarOpen={false} onBack={()=>{}} onStart={()=>{}} onStop={()=>{}} /></LangProvider>;
beforeEach(()=>{localStorage.setItem('lc-lang','en');vi.clearAllMocks()});

it('retains dirty settings through runtime and external configuration refreshes',async()=>{
 const view=render(<View p={project}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 const input=screen.getAllByRole('spinbutton')[0] as HTMLInputElement;
 fireEvent.change(input,{target:{value:'5180'}});
 view.rerender(<View p={{...project,revision:2,frontendStatus:'syncing'}}/>);
 expect(input.value).toBe('5180');
 view.rerender(<View p={{...project,revision:3,configRevision:2,port:5190}}/>);
 expect(input.value).toBe('5180');
 fireEvent.click(screen.getByRole('button',{name:'Save Project Settings'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 expect(vi.mocked(UpdateProjectSettings).mock.calls[0][2]).toBe(1);
});

it('preserves service topology and backend delivery settings when saving',async()=>{
 const config={...project.config,services:[{serviceID:'frontend',role:'frontend'},{serviceID:'backend',role:'backend'}],backendEndpoint:{mode:'local',apiPrefix:'/api'},vercelDelivery:{mode:'git'}};
 render(<View p={{...project,config} as unknown as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 expect((screen.getAllByRole('spinbutton')[0] as HTMLInputElement).disabled).toBe(true);
 const publishing=screen.getByDisplayValue('Off (Local Only - 127.0.0.1)');
 fireEvent.change(publishing,{target:{value:'temporary'}});
 fireEvent.click(screen.getByRole('button',{name:'Save Project Settings'}));
 await waitFor(()=>expect(UpdateProjectSettings).toHaveBeenCalled());
 const saved=vi.mocked(UpdateProjectSettings).mock.calls[0][1];
 expect(saved.services).toEqual(config.services);
 expect(saved.backendEndpoint).toEqual(config.backendEndpoint);
 expect(saved.vercelDelivery).toEqual(config.vercelDelivery);
 expect(saved.run).toEqual(config.run);
});

it('locks settings while a paired application is partially running',()=>{
 render(<View p={{...project,status:'error',processStatus:'partial'}}/>);
 fireEvent.click(screen.getByRole('button',{name:'Settings'}));
 expect((screen.getAllByRole('spinbutton')[0] as HTMLInputElement).disabled).toBe(true);
 expect(screen.getByRole('button',{name:'Stop and Edit'})).toBeTruthy();
});


it('retries only the failed frontend in a partial application',async()=>{
 const services=[{serviceID:'backend',role:'backend',status:'running',health:'healthy',port:8080,runID:'be-run'},{serviceID:'frontend',role:'frontend',status:'failed',health:'unhealthy',port:5173,runID:'fe-run'}];
 render(<View p={{...project,status:'error',processStatus:'partial',services} as ProjectState}/>);
 fireEvent.click(screen.getByRole('button',{name:'Start frontend'}));
 await waitFor(()=>expect(StartService).toHaveBeenCalledWith('p1','frontend'));
 expect(screen.getByRole('button',{name:'STOP'})).toBeTruthy();
});
