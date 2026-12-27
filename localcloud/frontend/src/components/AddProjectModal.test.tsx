import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { CloneApplication, LoadConfig, ListRuntimeCandidates, ListRuntimeCatalog, PickImportService, SaveApplication, SaveComposeImport, ScanApplication, StartApplication } from '../../wailsjs/go/main/App';
import { LangProvider } from '../i18n';
import { core, runtimes, scanner } from '../../wailsjs/go/models';
import { AddProjectModal } from './AddProjectModal';

vi.mock('../../wailsjs/runtime/runtime', () => ({OnFileDrop: vi.fn(), OnFileDropOff: vi.fn()}));
vi.mock('../../wailsjs/go/main/App', () => ({
  PickDirectory: vi.fn(async () => '/workspace'),
  PickComposeImport: vi.fn(async () => '/workspace/compose.yaml'),
  ReviewComposeImport: vi.fn(async () => [{serviceID:'web',image:'sha256:fixture',argv:['node','server.js'],fingerprint:'reviewed',volumes:[{source:'state',target:'/data',readOnly:false}],bindMounts:[{source:'/workspace/config',target:'/config',readOnly:true},{source:'/workspace/uploads',target:'/uploads',readOnly:false}]}]),
  SaveComposeImport: vi.fn(async () => 'docker-project'),
  CloneApplication: vi.fn(async () => ({name:'Cloned API',rootDir:'/clone',hasBun:true,services:[{
    serviceID:'clone',rootDir:'/clone',role:'backend',runtime:'node',port:8081,
    recipe:{id:'node-package',devScript:'dev'}, devCommand:{executable:'npm',args:['run','dev']},
  }]})),
  PickImportService: vi.fn(async () => ({name:'Frontend',rootDir:'/frontend',hasBun:true,services:[{
    serviceID:'frontend',rootDir:'/frontend',role:'frontend',runtime:'node',port:8081,
    recipe:{id:'node-package',devScript:'dev'}, devCommand:{executable:'npm',args:['run','dev']},
  }]})),
  LoadConfig: vi.fn(async () => ({defaultRunConfig:{memoryMB:2048,cpuCores:3}})),
  ScanApplication: vi.fn(async () => ({name:'API',rootDir:'/workspace',hasBun:true,services:[{
    serviceID:'api',rootDir:'/workspace',role:'backend',runtime:'node',port:8080,
    recipe:{id:'node-package',devScript:'dev'}, devCommand:{executable:'npm',args:['run','dev']},
  }]})),
  ListRuntimeCandidates: vi.fn(async () => [runtimes.SystemCandidate.createFrom({product:'node',version:'22.0.0',source:'system',path:'/usr/bin/node'})]),
  ListRuntimeCatalog: vi.fn(async () => [
    {catalogEntry:{id:'node-20',product:'node',version:'20.18.0'},available:true,installed:true},
    {catalogEntry:{id:'go-1',product:'go',version:'1.23.1'},available:true,installed:true},
    {catalogEntry:{id:'node-not-installed',product:'node',version:'22.0.0'},available:true,installed:false},
  ]),
  SaveApplication: vi.fn(async () => 'p'),
  StartApplication: vi.fn(),
}));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(LoadConfig).mockResolvedValue(core.AppConfig.createFrom({defaultRunConfig:core.RunConfigSave.createFrom({memoryMB:2048,cpuCores:3})}));
  localStorage.setItem('lc-lang', 'en');
});

it('reviews manifest recipes without submitting a conflicting command or launching on save', async () => {
  const prototype = HTMLDialogElement.prototype;
  const original = Object.getOwnPropertyDescriptor(prototype, 'showModal');
  Object.defineProperty(prototype, 'showModal', {configurable: true, value(this: HTMLDialogElement) { this.open = true; }});
  try {
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.click(screen.getByRole('button',{name:'Browse folders'}));
    const runtime = await screen.findByLabelText('api runtime version');
    await screen.findByRole('option',{name:'Managed Node.js 20.18.0'});
    expect(screen.queryByRole('option',{name:/Managed Go/})).toBeNull();
    expect((screen.getByRole('option',{name:/Managed Node.js 22.0.0/}) as HTMLOptionElement).disabled).toBe(true);
    fireEvent.change(runtime,{target:{value:'node-20'}});
    fireEvent.click(screen.getByRole('button',{name:'Review settings'}));
    expect(screen.getByText('api: node-package dev')).toBeTruthy();
    expect(screen.getByText('Runtime: Managed Node.js 20.18.0')).toBeTruthy();
    fireEvent.click(screen.getByRole('button',{name:'Save only'}));
    await waitFor(()=>expect(SaveApplication).toHaveBeenCalledWith('/workspace',expect.objectContaining({services:[expect.objectContaining({recipe:expect.objectContaining({id:'node-package'}),devCommand:undefined,runtimeSelection:expect.objectContaining({source:'managed',catalogID:'node-20'})})]})));
    expect(StartApplication).not.toHaveBeenCalled();
  } finally {
    if (original) Object.defineProperty(prototype, 'showModal', original);
    else Reflect.deleteProperty(prototype, 'showModal');
  }
});

it('applies saved resource and compatible Bun preferences to folder and added-service imports', async () => {
  const previous = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {configurable:true,value(this:HTMLDialogElement){this.open=true;}});
  vi.mocked(ListRuntimeCandidates).mockResolvedValueOnce([
    runtimes.SystemCandidate.createFrom({product:'node',version:'22.0.0',source:'system',path:'/usr/bin/node'}),
    runtimes.SystemCandidate.createFrom({product:'bun',version:'1.2.0',source:'system',path:'/usr/bin/bun'}),
  ]);
  localStorage.setItem('lc-default-runtime', 'bun');
  try {
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.click(screen.getByRole('button',{name:'Browse folders'}));
    expect((await screen.findByLabelText('RAM (MB)') as HTMLInputElement).value).toBe('2048');
    expect((screen.getByLabelText('CPU cores') as HTMLInputElement).value).toBe('3');
    expect((screen.getByRole('group',{name:'api'}).querySelectorAll('select')[1] as HTMLSelectElement).value).toBe('bun');
    fireEvent.change(screen.getByLabelText('CPU cores'),{target:{value:'4'}});
    fireEvent.click(screen.getByRole('button',{name:'Add another service folder'}));
    await waitFor(()=>expect(screen.getAllByLabelText('RAM (MB)')).toHaveLength(2));
    expect((screen.getAllByLabelText('RAM (MB)')[1] as HTMLInputElement).value).toBe('2048');
    expect((screen.getAllByLabelText('CPU cores')[0] as HTMLInputElement).value).toBe('4');
    expect((screen.getAllByLabelText('CPU cores')[1] as HTMLInputElement).value).toBe('3');
    expect((screen.getByRole('group',{name:'frontend'}).querySelectorAll('select')[1] as HTMLSelectElement).value).toBe('bun');
  } finally {
    localStorage.removeItem('lc-default-runtime');
    if(previous)Object.defineProperty(HTMLDialogElement.prototype,'showModal',previous);
    else Reflect.deleteProperty(HTMLDialogElement.prototype,'showModal');
  }
});

it('uses saved limits for clone imports and falls back when preferred Bun is unavailable', async () => {
  const previous = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {configurable:true,value(this:HTMLDialogElement){this.open=true;}});
  localStorage.setItem('lc-default-runtime', 'node');
  try {
    vi.mocked(LoadConfig).mockResolvedValueOnce(core.AppConfig.createFrom({defaultRunConfig:core.RunConfigSave.createFrom({memoryMB:2048,cpuCores:3})}));
    vi.mocked(CloneApplication).mockResolvedValueOnce(scanner.ApplicationScanResult.createFrom({name:'Cloned API',rootDir:'/clone',services:[scanner.ServiceCandidate.createFrom({serviceID:'clone',rootDir:'/clone',role:'backend',runtime:'node',port:8081,recipe:{id:'node-package',devScript:'dev'},devCommand:{executable:'npm',args:['run','dev']}})]}));
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.change(screen.getByLabelText('Repository HTTPS URL'),{target:{value:'https://example.com/repo.git'}});
    fireEvent.click(screen.getByRole('button',{name:'Choose destination and clone'}));
    expect((await screen.findByLabelText('RAM (MB)') as HTMLInputElement).value).toBe('2048');
    expect((screen.getByLabelText('CPU cores') as HTMLInputElement).value).toBe('3');
    expect((screen.getByRole('group',{name:'clone'}).querySelectorAll('select')[1] as HTMLSelectElement).value).toBe('node');
  } finally {
    localStorage.removeItem('lc-default-runtime');
    if(previous)Object.defineProperty(HTMLDialogElement.prototype, 'showModal', previous);
    else Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
  }
});

it('keeps safe limits when saved settings or runtime detection are unavailable', async () => {
  const previous = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {configurable:true,value(this:HTMLDialogElement){this.open=true;}});
  try {
    vi.mocked(ListRuntimeCandidates).mockRejectedValueOnce(new Error('Runtime detection unavailable'));
    vi.mocked(LoadConfig).mockRejectedValueOnce(new Error('Configuration unavailable'));
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.click(screen.getByRole('button',{name:'Browse folders'}));
    expect((await screen.findByLabelText('RAM (MB)') as HTMLInputElement).value).toBe('512');
    expect((screen.getByLabelText('CPU cores') as HTMLInputElement).value).toBe('1');
    expect((screen.getByRole('group',{name:'api'}).querySelectorAll('select')[1] as HTMLSelectElement).value).toBe('node');
  } finally {
    if(previous)Object.defineProperty(HTMLDialogElement.prototype, 'showModal', previous);
    else Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
  }
});
it('does not approve hosted PHP launch on a host without FrankenPHP support', async () => {
  vi.mocked(ScanApplication).mockResolvedValueOnce(scanner.ApplicationScanResult.createFrom({name:'PHP',rootDir:'/workspace',services:[{serviceID:'web',rootDir:'/workspace',role:'web',runtime:'php',port:8080,recipe:{id:'php',phpDocumentRoot:'.',phpEntryPoint:'index.php'}}]}));
  vi.mocked(ListRuntimeCandidates).mockResolvedValueOnce([runtimes.SystemCandidate.createFrom({product:'php',version:'8.5.11',path:'C:/php.exe'}),runtimes.SystemCandidate.createFrom({product:'frankenphp',version:'1.12.7',path:'C:/frankenphp.exe',probeOutput:'FrankenPHP v1.12.7 PHP 8.5.11 Caddy v2.11.7 fixture'})]);
  vi.mocked(ListRuntimeCatalog).mockResolvedValueOnce([runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'php-linux',product:'frankenphp',version:'1.12.7'},available:false,installed:false})]);
  const previous = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype,'showModal');
  Object.defineProperty(HTMLDialogElement.prototype,'showModal',{configurable:true,value(this:HTMLDialogElement){this.open=true;}});
  try {
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.click(screen.getByRole('button',{name:'Browse folders'}));
    await screen.findByRole('option',{name:'System FrankenPHP (not detected or unsupported)'});
    fireEvent.click(screen.getByRole('button',{name:'Review settings'}));
    expect((screen.getByRole('button',{name:'Start locally'}) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button',{name:'Save only'}) as HTMLButtonElement).disabled).toBe(false);
    expect(StartApplication).not.toHaveBeenCalled();
  } finally {
    if(previous)Object.defineProperty(HTMLDialogElement.prototype,'showModal',previous);
    else Reflect.deleteProperty(HTMLDialogElement.prototype,'showModal');
  }
});

it('saves a reviewed Compose service without launching', async () => {
  const previous = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {configurable:true,value(this:HTMLDialogElement){this.open=true;}});
  try {
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.click(screen.getByRole('button',{name:'Import Docker Compose'}));
    fireEvent.change(await screen.findByLabelText('Compose service'),{target:{value:'web'}});
    fireEvent.change(screen.getByLabelText('Folders or files the container can change (one per line)'),{target:{value:'uploads'}});
    fireEvent.click(screen.getByRole('button',{name:'Review settings'}));
    expect(await screen.findByText('["node","server.js"]')).toBeTruthy();
    expect(screen.getByText('Named volume state to /data (read/write)')).toBeTruthy();
    expect(screen.getByText('Host path /workspace/config to /config (read-only)')).toBeTruthy();
    expect(screen.getByText('Host path /workspace/uploads to /uploads (read/write)')).toBeTruthy();
    expect(screen.getByText('Stopping or removing this project keeps the data in named volumes.')).toBeTruthy();
    fireEvent.click(screen.getByRole('button',{name:'Save only'}));
    await waitFor(()=>expect(SaveComposeImport).toHaveBeenCalledWith('/workspace/compose.yaml', [expect.objectContaining({
      runtimeKind:'docker', docker:expect.objectContaining({selectedService:'web',reviewFingerprint:'reviewed',writableMountSubpaths:['uploads']}),
    })]));
    expect(StartApplication).not.toHaveBeenCalled();
  } finally {
    if (previous) Object.defineProperty(HTMLDialogElement.prototype,'showModal',previous);
    else Reflect.deleteProperty(HTMLDialogElement.prototype,'showModal');
  }
});

it('reviews custom build and production argv before launching', async () => {
  const previous = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {configurable:true,value(this:HTMLDialogElement){this.open=true;}});
  try {
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.click(screen.getByRole('button',{name:'Browse folders'}));
    fireEvent.click(await screen.findByRole('button',{name:'Use custom command'}));
    fireEvent.change(screen.getByLabelText('Run mode'),{target:{value:'command'}});
    fireEvent.change(screen.getByLabelText('Build executable'),{target:{value:'compiler'}});
    fireEvent.change(screen.getByRole('group',{name:'Build command'}).querySelector('textarea')!,{target:{value:'--out\npath with spaces'}});
    fireEvent.change(screen.getByLabelText('Production executable'),{target:{value:'server'}});
    fireEvent.click(screen.getByRole('button',{name:'Review settings'}));
    expect(screen.getByText('api: ["compiler","--out","path with spaces"] / ["server"]')).toBeTruthy();
    expect(StartApplication).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button',{name:'Build and start locally'}));
    await waitFor(()=>expect(StartApplication).toHaveBeenCalledWith('p'));
    expect(SaveApplication).toHaveBeenCalledWith('/workspace',expect.objectContaining({services:[expect.objectContaining({previewKind:'command',buildCommand:expect.objectContaining({executable:'compiler',args:['--out','path with spaces']}),previewCommand:expect.objectContaining({executable:'server'}),devCommand:undefined})]}));
  } finally {
    if (previous) Object.defineProperty(HTMLDialogElement.prototype,'showModal',previous);
    else Reflect.deleteProperty(HTMLDialogElement.prototype,'showModal');
  }
});
