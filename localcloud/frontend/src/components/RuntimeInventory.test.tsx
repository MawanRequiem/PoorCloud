import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { CancelOperation, GetOperation, InstallRuntime, ListRuntimeCandidates, ListRuntimeCatalog, RemoveManagedRuntime } from '../../wailsjs/go/main/App';
import { operations, runtimes } from '../../wailsjs/go/models';
import { LangProvider, useLang } from '../i18n';
import { STRINGS } from '../i18n/strings';
import type { ProjectState } from '../types';
import { RuntimeInventory } from './RuntimeInventory';
import { RuntimeSelection, runtimeChoice } from './RuntimeSelection';

it('resolves each service to its own installed runtime version', () => {
  const catalog = [
    {catalogEntry:{id:'node-20',product:'node',version:'20.18.0',os:'windows',arch:'amd64'},available:true,installed:true,inUse:false,diskSizeBytes:1},
    {catalogEntry:{id:'node-22',product:'node',version:'22.17.1',os:'windows',arch:'amd64'},available:true,installed:true,inUse:false,diskSizeBytes:1},
  ];
  const inventory = {catalog:catalog as unknown as runtimes.RuntimeStatus[],candidates:[]};
  const oldChoice = runtimeChoice({serviceID:'old',runtime:'node',runtimeKind:'native',runtimeSelection:{source:'managed',catalogID:'node-20'}},inventory);
  const newChoice = runtimeChoice({serviceID:'new',runtime:'node',runtimeKind:'native',runtimeSelection:{source:'managed',catalogID:'node-22'}},inventory);
  expect(oldChoice.label).toBe('Managed Node.js 20.18.0');
  expect(newChoice.label).toBe('Managed Node.js 22.17.1');
});

vi.mock('../../wailsjs/go/main/App',()=>({
  ListRuntimeCandidates:vi.fn(async()=>[]),
  ListRuntimeCatalog:vi.fn(async()=>[
    runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'node-active',product:'node',version:'22.0.0',os:'linux',arch:'amd64'},available:true,installed:true,inUse:true,diskSizeBytes:1048576}),
    runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'node-old',product:'node',version:'20.18.0',os:'linux',arch:'amd64'},available:true,installed:true,inUse:false,diskSizeBytes:1048576}),
    runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'go-1',product:'go',version:'1.23.1',os:'linux',arch:'amd64'},available:true,installed:false,inUse:false,diskSizeBytes:0}),
  ]),
  RemoveManagedRuntime:vi.fn().mockResolvedValue(undefined),
  InstallRuntime:vi.fn(), GetOperation:vi.fn(), CancelOperation:vi.fn().mockResolvedValue(undefined),
}));

beforeEach(()=>{sessionStorage.clear();vi.clearAllMocks();localStorage.setItem('lc-lang','en');});

it('renders runtime selection in both languages without changing the stored choice',()=>{
 const service={serviceID:'api',runtime:'node',runtimeKind:'native',runtimeSelection:{source:'managed',catalogID:'node-old'}} as const;
 const inventory={catalog:[runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'node-old',product:'node',version:'20.18.0'},available:true,installed:true})],candidates:[]};
 localStorage.setItem('lc-lang','en');
 const view=render(<LangProvider><RuntimeSelection service={service} inventory={inventory} onChange={()=>{}}/></LangProvider>);
 expect(screen.getByLabelText('api runtime version')).toHaveProperty('value','node-old');
 expect(screen.getByRole('option',{name:'Managed Node.js 20.18.0'})).toBeTruthy();
 view.unmount();
 localStorage.setItem('lc-lang','id');
 render(<LangProvider><RuntimeSelection service={service} inventory={inventory} onChange={()=>{}}/></LangProvider>);
 expect(screen.getByLabelText('Versi runtime api')).toHaveProperty('value','node-old');
 expect(screen.getByRole('option',{name:'Dikelola Node.js 20.18.0'})).toBeTruthy();
});

it('updates runtime labels when the language changes without remounting', () => {
  function LanguageSwitch() {
    const { lang, setLang } = useLang();
    return <button type="button" onClick={() => setLang(lang === 'en' ? 'id' : 'en')}>Switch language</button>;
  }
  const service={serviceID:'api',runtime:'node',runtimeKind:'native'} as const;
  render(<LangProvider><LanguageSwitch/><RuntimeSelection service={service} inventory={{catalog:[],candidates:[]}} onChange={()=>{}}/></LangProvider>);
  expect(screen.getByLabelText('api runtime version')).toBeTruthy();
  fireEvent.click(screen.getByRole('button',{name:'Switch language'}));
  expect(screen.getByLabelText('Versi runtime api')).toBeTruthy();
});

it('updates active runtime installation status when the language changes', async () => {
  vi.mocked(InstallRuntime).mockResolvedValue(operations.OperationState.createFrom({id:'op-active',runtimeCatalogID:'go-1',phase:'installing',status:'running'}));
  vi.mocked(GetOperation).mockReturnValue(new Promise(() => {}));
  function LanguageSwitch() {
    const {lang,setLang} = useLang();
    return <button type="button" onClick={()=>setLang(lang === 'en' ? 'id' : 'en')}>Switch language</button>;
  }
  render(<LangProvider><LanguageSwitch/><RuntimeInventory projects={[]}/></LangProvider>);
  fireEvent.click(await screen.findByRole('button',{name:'Install Go 1.23.1'}));
  fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button',{name:'Install version'}));
  expect(await screen.findByText('Installing go-1…')).toBeTruthy();
  fireEvent.click(screen.getByRole('button',{name:'Switch language'}));
  expect(screen.getByText('Memasang go-1…')).toBeTruthy();
});

it('localizes available, unavailable selected, and pending system runtime choices', () => {
const service = {serviceID:'api',runtime:'node',runtimeKind:'native',runtimeSelection:{source:'managed',catalogID:'node-missing'}} as const;
const inventory = {
catalog:[runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'node-available',product:'node',version:'20.18.0'},available:true,installed:true}), runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'node-missing',product:'node',version:'20.18.0'},available:false,installed:false})],
candidates:[],
};
const choice = runtimeChoice(service, inventory, STRINGS.id);
expect(choice.selected).toBe('node-missing');
expect(choice.label).toBe('Dikelola node-missing (tidak tersedia)');
const installed = runtimeChoice({...service,runtimeSelection:{source:'managed',catalogID:'node-available'}}, inventory, STRINGS.id);
expect(installed.label).toBe('Dikelola Node.js 20.18.0');
const system = runtimeChoice({...service,runtimeSelection:{source:'system'}}, inventory, STRINGS.id);
expect(system.selected).toBe('system');
expect(system.label).toBe('Sistem Node.js (tidak terdeteksi atau tidak didukung)');
const pending = runtimeChoice({...service,runtimeSelection:{source:'system'}}, {}, STRINGS.id);
expect(pending.selected).toBe('system');
expect(pending.label).toBe('Sistem Node.js (mendeteksi…)');
});
it('keeps keyboard focus in removal confirmation and returns it on Escape', async () => {
  render(<LangProvider><RuntimeInventory projects={[]}/></LangProvider>);
  const trigger = await screen.findByRole('button', {name: 'Remove Node.js 20.18.0'});
  trigger.focus();
  fireEvent.click(trigger);
  const dialog = screen.getByRole('alertdialog');
  const cancel = within(dialog).getByRole('button', {name: 'Cancel'});
  const remove = within(dialog).getByRole('button', {name: 'Remove version'});
  expect(document.activeElement).toBe(cancel);
  fireEvent.keyDown(cancel, {key: 'Tab', shiftKey: true});
  expect(document.activeElement).toBe(remove);
  fireEvent.keyDown(remove, {key: 'Tab'});
  expect(document.activeElement).toBe(cancel);
  fireEvent.keyDown(cancel, {key: 'Escape'});
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(RemoveManagedRuntime).not.toHaveBeenCalled();
});

it('blocks leased removal and requires explicit consent for a stopped project reference',async()=>{
  const project = {name:'Fixture',config:{services:[{serviceID:'web',runtimeSelection:{source:'managed',catalogID:'node-old'}}]}} as ProjectState;
  render(<LangProvider><RuntimeInventory projects={[project]}/></LangProvider>);
  expect((await screen.findByRole('button',{name:'Remove Node.js 22.0.0'}) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole('button',{name:'Remove Node.js 20.18.0'}));
  const dialog = screen.getByRole('alertdialog');
  expect(within(dialog).getByText(/Saved projects reference this version: Fixture \/ web/)).toBeTruthy();
  expect(RemoveManagedRuntime).not.toHaveBeenCalled();
  fireEvent.click(within(dialog).getByRole('button',{name:'Remove version'}));
  await waitFor(()=>expect(RemoveManagedRuntime).toHaveBeenCalledWith('node-old'));
});

it('installs after consent and reports verified success', async () => {
  vi.mocked(InstallRuntime).mockResolvedValue(operations.OperationState.createFrom({id:'op-success',runtimeCatalogID:'go-1',phase:'complete',status:'succeeded'}));
  vi.mocked(GetOperation).mockResolvedValue(operations.OperationState.createFrom({id:'op-success',runtimeCatalogID:'go-1',phase:'complete',status:'succeeded'}));
  render(<LangProvider><RuntimeInventory projects={[]}/></LangProvider>);
  fireEvent.click(await screen.findByRole('button',{name:'Install Go 1.23.1'}));
  fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button',{name:'Install version'}));
  await waitFor(()=>expect(InstallRuntime).toHaveBeenCalledWith('go-1'));
  expect(await screen.findByText('Verified runtime installed.')).toBeTruthy();
});

it('retries a failed operation poll', async () => {
  vi.mocked(InstallRuntime).mockResolvedValue(operations.OperationState.createFrom({id:'op-retry',runtimeCatalogID:'go-1',phase:'installing',status:'running'}));
  vi.mocked(GetOperation).mockRejectedValueOnce(new Error('temporary poll failure')).mockResolvedValueOnce(operations.OperationState.createFrom({id:'op-retry',runtimeCatalogID:'go-1',phase:'complete',status:'succeeded'}));
  render(<LangProvider><RuntimeInventory projects={[]}/></LangProvider>);
  fireEvent.click(await screen.findByRole('button',{name:'Install Go 1.23.1'}));
  fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button',{name:'Install version'}));
  fireEvent.click(await screen.findByRole('button',{name:'Retry status'}));
  expect(await screen.findByText('Verified runtime installed.')).toBeTruthy();
});

it('shows unavailable host and translated system detection error', async () => {
  vi.mocked(ListRuntimeCatalog).mockResolvedValue([
    runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'node-other',product:'node',version:'99.0.0',os:'other',arch:'other'},available:false,installed:false,inUse:false,diskSizeBytes:0}),
  ]);
  vi.mocked(ListRuntimeCandidates).mockRejectedValue(new Error('probe failed'));
  localStorage.setItem('lc-lang','id');
  render(<LangProvider><RuntimeInventory projects={[]}/></LangProvider>);
  fireEvent.click(await screen.findByText('Tidak tersedia di host ini (1)'));
  expect(screen.getByText(/Node.js 99.0.0 · other \/ other/)).toBeTruthy();
  expect((await screen.findByRole('alert')).textContent).toContain('Deteksi sistem gagal: Error: probe failed');
  vi.mocked(ListRuntimeCatalog).mockResolvedValue([
    runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'node-active',product:'node',version:'22.0.0',os:'linux',arch:'amd64'},available:true,installed:true,inUse:true,diskSizeBytes:1048576}),
    runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'node-old',product:'node',version:'20.18.0',os:'linux',arch:'amd64'},available:true,installed:true,inUse:false,diskSizeBytes:1048576}),
    runtimes.RuntimeStatus.createFrom({catalogEntry:{id:'go-1',product:'go',version:'1.23.1',os:'linux',arch:'amd64'},available:true,installed:false,inUse:false,diskSizeBytes:0}),
  ]);
  vi.mocked(ListRuntimeCandidates).mockResolvedValue([]);
});

it('requires installation consent and recovers a cancellable operation after remount',async()=>{
  const running = operations.OperationState.createFrom({id:'op1',runtimeCatalogID:'go-1',phase:'installing',status:'running'});
  vi.mocked(InstallRuntime).mockResolvedValue(running);
  vi.mocked(GetOperation).mockResolvedValue(running);
  const view = render(<LangProvider><RuntimeInventory projects={[]}/></LangProvider>);
  fireEvent.click(await screen.findByRole('button',{name:'Install Go 1.23.1'}));
  expect(InstallRuntime).not.toHaveBeenCalled();
  fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button',{name:'Install version'}));
  await waitFor(()=>expect(GetOperation).toHaveBeenCalledWith('op1'));
  view.unmount();
  render(<LangProvider><RuntimeInventory projects={[]}/></LangProvider>);
  fireEvent.click(screen.getByRole('button',{name:'Cancel installation'}));
  await waitFor(()=>expect(CancelOperation).toHaveBeenCalledWith('op1'));
});
