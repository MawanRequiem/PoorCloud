import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { CancelOperation, DiscardDockerReview, DockerComposeStackAction, DockerContainerAction, DockerResourceAction, GetOperation, PickDockerBuild, ReviewDockerTransfer, ReviewDockerCreate, StartDockerOperation, ListDockerInfrastructure, ReadDockerContainerDetails, SetDockerLink, SetDockerLinkStartup } from '../../wailsjs/go/main/App';
import { Infrastructure } from './Infrastructure';
import { LangProvider } from '../i18n';
import { main, operations, projects } from '../../wailsjs/go/models';

vi.mock('../../wailsjs/go/main/App', () => ({
  ListDockerInfrastructure: vi.fn(async () => ({objects:[{id:'project-a',name:'project-a',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:0,owned:true}],composeAvailable:true})),
  DockerContainerAction: vi.fn(), DockerResourceAction: vi.fn(), DockerComposeStackAction: vi.fn(), SetDockerLink: vi.fn(), SetDockerLinkStartup: vi.fn(),
  ReadDockerContainerDetails: vi.fn(),
  PickDockerBuild: vi.fn(async () => ({id:'build-review', kind:'build', image:'fixture:local', context:'/workspace', dockerfile:'/workspace/Dockerfile', dockerfileSHA256:'reviewed-digest', daemon:'local-daemon'})),
  ReviewDockerTransfer: vi.fn(async (kind: string, image: string) => ({id:`${kind}-review`,kind,image,registry:'ghcr.io',daemon:'local-daemon',previousImage:'sha256:previous'})),
  ReviewDockerCreate: vi.fn(), StartDockerOperation: vi.fn(async () => ({id:'docker-operation',kind:'docker-build',status:'running'})),
  GetOperation: vi.fn(async () => ({id:'docker-operation',kind:'docker-build',status:'running'})),
  CancelOperation: vi.fn(async () => {}),
  DiscardDockerReview: vi.fn(async () => {}),
}));

beforeEach(() => {
sessionStorage.clear();
vi.clearAllMocks();
vi.mocked(ListDockerInfrastructure).mockReset().mockResolvedValue(new main.DockerInfrastructure({objects:[{id:'project-a',name:'project-a',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:0,owned:true}],composeAvailable:true}));
  vi.mocked(GetOperation).mockResolvedValue(new operations.OperationState({id:'docker-operation',kind:'docker-build',status:'running'}));
});

it('localizes Images and storage and Project links headings to Indonesian', async () => {
  localStorage.setItem('lc-lang', 'id');
  render(<LangProvider><Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()} /></LangProvider>);
  localStorage.removeItem('lc-lang');
  expect(await screen.findByRole('heading', { name: 'Citra dan penyimpanan' })).toBeTruthy();
  expect(screen.getByRole('heading', { name: 'Tautan proyek' })).toBeTruthy();
});

it('localizes infrastructure actions to Indonesian', async () => {
  localStorage.setItem('lc-lang', 'id');
  render(<LangProvider><Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()} /></LangProvider>);
  localStorage.removeItem('lc-lang');
  expect(await screen.findByRole('heading', { name: 'Infrastruktur' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Muat ulang' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Tinjau penarikan' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Tinjau pengiriman' })).toBeTruthy();
  expect(screen.getByRole('option', { name: 'Pilih proyek' })).toBeTruthy();
});
it('shows Indonesian infrastructure headings and Compose availability', async () => {
  localStorage.setItem('lc-lang', 'id');
  vi.mocked(ListDockerInfrastructure)
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[],composeAvailable:false}))
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[{id:'project-a',name:'project-a',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:0,owned:true}],composeAvailable:true}));
  render(<LangProvider><Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()} /></LangProvider>);
  localStorage.removeItem('lc-lang');
  expect(await screen.findByRole('heading', {name:'Kontainer'})).toBeTruthy();
  expect(screen.getByRole('heading', {name:'Citra'})).toBeTruthy();
  expect(screen.getByRole('heading', {name:'Volume'})).toBeTruthy();
  expect(screen.getByRole('heading', {name:'Jaringan'})).toBeTruthy();
  expect(screen.getByText(/^Docker Compose tidak tersedia\./)).toBeTruthy();
  expect(screen.queryByRole('heading', {name:'Stack Compose'})).toBeNull();
  fireEvent.click(screen.getByRole('button', {name:'Muat ulang'}));
  expect(await screen.findByRole('heading', {name:'Stack Compose'})).toBeTruthy();
  await waitFor(() => expect(screen.queryByText(/^Docker Compose tidak tersedia\./)).toBeNull());
});
it('disables Compose actions for stacks without ownership', async () => {
  const stack = {id:'project-a',name:'project-a',kind:'compose',daemon:'daemon-a',status:'stopped',linkedProjects:0,owned:false};
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[stack],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  expect((await screen.findByRole('button',{name:'Start stack'}) as HTMLButtonElement).disabled).toBe(true);
});
it('reviews external Compose member IDs before linking the stack to the selected project', async () => {
  const first = {id:'b'.repeat(64),name:'worker-b',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:0,linkedProjectIDs:[],owned:false};
  const second = {id:'a'.repeat(64),name:'worker-a',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:0,linkedProjectIDs:[],owned:false};
  const stack = {id:'external-stack',name:'external-stack',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:0,linkedProjectIDs:[],owned:false,memberIDs:[first.id,second.id].sort()};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[first,stack,second],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  fireEvent.click(await screen.findByRole('button',{name:'Link containers'}));
  const review = await screen.findByRole('alertdialog');
  expect(review.textContent).toContain('Alpha');
  expect(review.textContent).toContain('project-alpha');
  expect(review.textContent).toContain('daemon-a');
  expect(review.textContent).toContain('external-stack');
  const textbox = within(review).getByRole('textbox',{name:'Container IDs'}) as HTMLTextAreaElement;
  expect(textbox.readOnly).toBe(true);
  expect(textbox.value).toBe([second.id,first.id].join('\n'));
  expect(review.textContent).toContain(first.id);
  expect(review.textContent).toContain(second.id);
  fireEvent.click(within(review).getByRole('button',{name:/Cancel/i}));
await waitFor(()=>expect(screen.queryByRole('alertdialog')).toBeNull());
expect(SetDockerLink).not.toHaveBeenCalled();
  fireEvent.click(await screen.findByRole('button',{name:'Link containers'}));
  fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button',{name:'Link containers'}));
  await waitFor(()=>expect(SetDockerLink).toHaveBeenCalledTimes(1));
  expect(SetDockerLink).toHaveBeenCalledWith('project-alpha',stack,true);
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});

it('reviews startup for an external Compose stack only when every member is exclusively linked', async () => {
  const memberA = {id:'a'.repeat(64),name:'member-a',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false};
  const memberB = {id:'b'.repeat(64),name:'member-b',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false};
  const stack = {id:'external-stack',name:'external-stack',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false,memberIDs:[memberA.id,memberB.id].sort()};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[{daemon:'daemon-a',containerID:memberA.id,name:memberA.name},{daemon:'daemon-a',containerID:memberB.id,name:memberB.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[memberA,stack,memberB],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  fireEvent.click(await screen.findByRole('button',{name:'Start linked containers with project'}));
  const review = await screen.findByRole('alertdialog');
  expect(review.textContent).toContain('Alpha');
  expect(review.textContent).toContain('project-alpha');
  expect(review.textContent).toContain('daemon-a');
  expect(review.textContent).toContain('external-stack');
  expect(review.textContent).toContain(memberA.id);
  expect(review.textContent).toContain(memberB.id);
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
  fireEvent.click(within(review).getByRole('button',{name:'Start linked containers with project'}));
  await waitFor(()=>expect(SetDockerLinkStartup).toHaveBeenCalledWith('project-alpha',stack,true));
  expect(SetDockerLink).not.toHaveBeenCalled();
});

it('localizes external Compose link and startup consent buttons to Indonesian', async () => {
  localStorage.setItem('lc-lang','id');
  const member = {id:'a'.repeat(64),name:'member',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false};
  const unlinkedMember = {id:'b'.repeat(64),name:'unlinked-member',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:0,linkedProjectIDs:[],owned:false};
  const unlinkedStack = {id:'unlinked-stack',name:'unlinked-stack',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:0,linkedProjectIDs:[],owned:false,memberIDs:[unlinkedMember.id]};
  const linkedStack = {id:'linked-stack',name:'linked-stack',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false,memberIDs:[member.id]};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[{daemon:'daemon-a',containerID:member.id,name:member.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[member,unlinkedMember,unlinkedStack,linkedStack],composeAvailable:true}));
  render(<LangProvider><Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/></LangProvider>);
  localStorage.removeItem('lc-lang');
  fireEvent.change(await screen.findByLabelText('Proyek'),{target:{value:'project-alpha'}});
  const linkButton = await screen.findByRole('button',{name:'Tautkan kontainer'});
  const startupButton = screen.getByRole('button',{name:'Mulai kontainer tertaut bersama proyek'});
  expect(linkButton).toBeTruthy();
  expect(startupButton).toBeTruthy();
  expect(linkButton).toBeTruthy();
  expect(startupButton).toBeTruthy();
  fireEvent.click(startupButton);
  const review = await screen.findByRole('alertdialog');
  expect(review.textContent).toContain('linked-stack');
  expect(review.textContent).not.toContain('unlinked-stack');
  expect(within(review).getByRole('button',{name:'Mulai kontainer tertaut bersama proyek'})).toBeTruthy();
});

it('refuses external Compose startup consent when member count matches but consumer ID is swapped', async () => {
  const member = {id:'a'.repeat(64),name:'current-member',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false};
  const replaced = {id:'b'.repeat(64),name:'replacement-member',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-beta'],owned:false};
  const stack = {id:'stale-stack',name:'stale-stack',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false,memberIDs:[replaced.id]};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[{daemon:'daemon-a',containerID:member.id,name:member.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[member,replaced,stack],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  expect(screen.queryByRole('button',{name:'Start linked containers with project'})).toBeNull();
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});

it('does not offer external Compose startup consent for shared, missing, or owned members', async () => {
  const shared = {id:'c'.repeat(64),name:'shared',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:2,linkedProjectIDs:['project-alpha','project-beta'],owned:false};
  const owned = {id:'d'.repeat(64),name:'owned',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:true};
  const stacks = [
    {id:'shared-stack',name:'shared-stack',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:2,linkedProjectIDs:['project-alpha','project-beta'],owned:false,memberIDs:[shared.id]},
    {id:'missing-stack',name:'missing-stack',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false,memberIDs:['e'.repeat(64)]},
    {id:'owned-stack',name:'owned-stack',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false,memberIDs:[owned.id]},
  ];
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[{daemon:'daemon-a',containerID:shared.id,name:shared.name},{daemon:'daemon-a',containerID:owned.id,name:owned.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[shared,owned,...stacks],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  expect(screen.queryByRole('button',{name:'Start linked containers with project'})).toBeNull();
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});

it('explains linked stack unavailability with the linked project count', async () => {
  const stack = {id:'project-a',name:'project-a',kind:'compose',daemon:'daemon-a',status:'stopped',linkedProjects:3,owned:true};
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[stack],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  expect((await screen.findByRole('button',{name:'Start stack'}) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText('Unavailable while linked to 3 projects.')).toBeTruthy();
});
it('promotes a renamed external container by daemon and full ID only after confirmation', async () => {
  const container = {id:'sha256:startup-container-full-id',name:'inventory-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false};
  const link = {daemon:'daemon-a',containerID:container.id,name:'renamed-service'};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[link]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  fireEvent.click(await screen.findByRole('button',{name:'Start with project'}));
  const review = await screen.findByRole('alertdialog');
  expect(within(review).getByText(/inventory-service/)).toBeTruthy();
  expect(review.textContent).toContain(container.daemon);
  expect(review.textContent).toContain(container.id);
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
  fireEvent.click(within(review).getByRole('button',{name:/Start with project/}));
  await waitFor(()=>expect(SetDockerLinkStartup).toHaveBeenCalledWith('project-alpha',container,true));
});

it('does not offer promotion for a same-ID link on another daemon', async () => {
  const container = {id:'same-container-id',name:'inventory-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-beta'],owned:false};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[{daemon:'daemon-b',containerID:container.id,name:'renamed-service'}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  expect(screen.queryByRole('button',{name:'Start with project'})).toBeNull();
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});

it('cancels startup promotion without changing the preference', async () => {
  const container = {id:'cancel-container-id',name:'cancel-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[{daemon:container.daemon,containerID:container.id,name:container.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  fireEvent.click(await screen.findByRole('button',{name:'Start with project'}));
  fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button',{name:/Cancel/i}));
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});

it('keeps Indonesian startup preference off when promotion write fails', async () => {
  localStorage.setItem('lc-lang','id');
  const container = {id:'failure-container-id',name:'failure-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:false};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[{daemon:container.daemon,containerID:container.id,name:container.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  vi.mocked(SetDockerLinkStartup).mockRejectedValueOnce(new Error('write failed'));
  render(<LangProvider><Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/></LangProvider>);
  localStorage.removeItem('lc-lang');
  fireEvent.change(await screen.findByLabelText('Proyek'),{target:{value:'project-alpha'}});
  fireEvent.click(await screen.findByRole('button',{name:/Mulai bersama proyek/i}));
  fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button',{name:/Mulai bersama proyek/i}));
  expect((await screen.findByRole('alert')).textContent).toContain('write failed');
  expect(await screen.findByRole('button',{name:/Mulai bersama proyek/i})).toBeTruthy();
  expect(DockerContainerAction).not.toHaveBeenCalled();
  expect(DockerComposeStackAction).not.toHaveBeenCalled();
});

it('does not offer startup promotion to shared containers or owned receipts', async () => {
  const shared = {id:'shared-startup-id',name:'shared-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:2,linkedProjectIDs:['project-alpha','project-beta'],owned:false};
const owned = {id:'owned-startup-id',name:'owned-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['project-alpha'],owned:true};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[
    {daemon:'daemon-a',containerID:shared.id,name:shared.name},
    {daemon:'daemon-a',containerID:owned.id,name:owned.name},
  ]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[shared,owned],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  expect(screen.queryByRole('button',{name:'Start with project'})).toBeNull();
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});

it('disables project startup from its existing link while offline', async () => {
  const link = {daemon:'offline-daemon',containerID:'offline-container-id',name:'offline-service',startWithProject:true};
  const managed = [{projectID:'project-alpha',name:'Alpha',config:{dockerLinks:[link]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'project-alpha'}});
  fireEvent.click(await screen.findByRole('button',{name:'Disable project startup'}));
  await waitFor(()=>expect(SetDockerLinkStartup).toHaveBeenCalledWith('project-alpha',expect.objectContaining({id:'offline-container-id',daemon:'offline-daemon'}),false));
});

it('shows same-name linked consumers by project ID once each', async () => {
  const container = {id:'shared-container-id',name:'shared-container',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:2,linkedProjectIDs:['beta','alpha'],owned:false};
  const links = [{daemon:'daemon-a',containerID:container.id,name:container.name}];
  const managed = [
    {projectID:'alpha',name:'API',config:{dockerLinks:links}},
    {projectID:'alpha',name:'API',config:{dockerLinks:links}},
    {projectID:'beta',name:'API',config:{dockerLinks:links}},
  ] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  const row = await screen.findByRole('row', {name:/shared-container/});
  expect(within(row).getByText('Shared by: API (alpha), API (beta)')).toBeTruthy();
  expect(within(row).getAllByText('Shared by: API (alpha), API (beta)')).toHaveLength(1);
  const projectOptions = within(screen.getByLabelText('Project')).getAllByRole('option').map(option => option.textContent);
  expect(projectOptions.filter(option => option === 'API (alpha)')).toHaveLength(1);
  expect(projectOptions.filter(option => option === 'API (beta)')).toHaveLength(1);
  expect(projectOptions.filter(option => option?.includes('API'))).toHaveLength(2);
});
it('shows dedicated attribution for one verified project link in English and Indonesian', async () => {
  const container = {id:'dedicated-container-id',name:'dedicated-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['api-project'],owned:false};
  const managed = [{projectID:'api-project',name:'API',config:{dockerLinks:[{daemon:container.daemon,containerID:container.id,name:container.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure)
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}))
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  const english = render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  const englishRow = await screen.findByRole('row', {name:/dedicated-service/});
  expect(within(englishRow).getByText('Dedicated to: API')).toBeTruthy();
  expect(within(englishRow).queryByText(/Shared by:/)).toBeNull();
  english.unmount();
  localStorage.setItem('lc-lang','id');
  const indonesian = render(<LangProvider><Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/></LangProvider>);
  localStorage.removeItem('lc-lang');
  const indonesianRow = await screen.findByRole('row', {name:/dedicated-service/});
  expect(within(indonesianRow).getByText('Khusus untuk: API')).toBeTruthy();
  expect(within(indonesianRow).queryByText(/Dibagikan oleh:/)).toBeNull();
  indonesian.unmount();
});
it('does not show dedicated attribution or startup action when linked project snapshot is stale', async () => {
  const container = {id:'stale-container-id',name:'stale-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:2,owned:false};
  const managed = [{projectID:'api-project',name:'API',config:{dockerLinks:[{daemon:container.daemon,containerID:container.id,name:container.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'api-project'}});
  const row = await screen.findByRole('row', {name:/stale-service/});
  expect(within(row).queryByText(/Dedicated to:/)).toBeNull();
  expect(within(row).queryByText(/Shared by:/)).toBeNull();
  expect(screen.queryByRole('button',{name:'Start with project'})).toBeNull();
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});
it('does not attribute or promote a same-count replacement consumer', async () => {
  const container = {id:'replaced-consumer-id',name:'replaced-service',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:['beta'],owned:false};
  const managed = [{projectID:'alpha',name:'Alpha',config:{dockerLinks:[{daemon:container.daemon,containerID:container.id,name:container.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'alpha'}});
  const row = await screen.findByRole('row', {name:/replaced-service/});
  expect(within(row).queryByText(/Dedicated to:/)).toBeNull();
  expect(within(row).queryByText(/Shared by:/)).toBeNull();
  expect(screen.queryByRole('button',{name:'Start with project'})).toBeNull();
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});
it('does not promote a container when its consumer IDs are empty', async () => {
  const container = {id:'empty-consumer-id',name:'empty-consumer',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:1,linkedProjectIDs:[],owned:false};
  const managed = [{projectID:'alpha',name:'Alpha',config:{dockerLinks:[{daemon:container.daemon,containerID:container.id,name:container.name}]}}] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  fireEvent.change(await screen.findByLabelText('Project'),{target:{value:'alpha'}});
  const row = await screen.findByRole('row', {name:/empty-consumer/});
  expect(within(row).queryByText(/Dedicated to:/)).toBeNull();
  expect(within(row).queryByText(/Shared by:/)).toBeNull();
  expect(screen.queryByRole('button',{name:'Start with project'})).toBeNull();
  expect(SetDockerLinkStartup).not.toHaveBeenCalled();
});
it('shows projects sharing a container only on the matching daemon and disables lifecycle actions', async () => {
  const container = {id:'shared-container-id',name:'shared-container',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:2,linkedProjectIDs:['web-project','api-project'],owned:false};
  const links = [{daemon:'daemon-a',containerID:container.id,name:container.name}];
  const managed = [
    {projectID:'api-project',name:'API',config:{dockerLinks:links}},
    {projectID:'web-project',name:'Web',config:{dockerLinks:links}},
    {projectID:'worker-project',name:'Worker',config:{dockerLinks:[{daemon:'daemon-b',containerID:container.id,name:container.name}]}}
  ] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()}/>);
  const row = await screen.findByRole('row', {name:/shared-container/});
  expect(within(row).getByText('Shared by: API, Web')).toBeTruthy();
  expect(within(row).queryByText(/Worker/)).toBeNull();
  expect((within(row).getByRole('button',{name:'Start'}) as HTMLButtonElement).disabled).toBe(true);
  expect((within(row).getByRole('button',{name:'Stop'}) as HTMLButtonElement).disabled).toBe(true);
});

it('localizes shared consumer attribution to Indonesian for the exact daemon and container ID', async () => {
  localStorage.setItem('lc-lang', 'id');
  const container = {id:'shared-container-id',name:'shared-container',kind:'container',daemon:'daemon-a',status:'running',linkedProjects:2,linkedProjectIDs:['web-project','api-project'],owned:false};
  const links = [{daemon:'daemon-a',containerID:container.id,name:container.name}];
  const managed = [
    {projectID:'api-project',name:'API',config:{dockerLinks:links}},
    {projectID:'web-project',name:'Web',config:{dockerLinks:links}},
    {projectID:'worker-project',name:'Worker',config:{dockerLinks:[{daemon:'daemon-b',containerID:container.id,name:container.name}]}}
  ] as unknown as projects.ProjectState[];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<LangProvider><Infrastructure sidebarOpen={false} managed={managed} onUpdated={vi.fn()} /></LangProvider>);
  localStorage.removeItem('lc-lang');
  const row = await screen.findByRole('row', {name:/shared-container/});
  expect(within(row).getByText('Dibagikan oleh: API, Web')).toBeTruthy();
  expect(within(row).queryByText(/Worker/)).toBeNull();
  expect((within(row).getByRole('button',{name:'Mulai'}) as HTMLButtonElement).disabled).toBe(true);
  expect((within(row).getByRole('button',{name:'Hentikan'}) as HTMLButtonElement).disabled).toBe(true);
});

it('starts and stops the exact reviewed stack on its target daemon', async () => {
  const stopped = {id:'project-a',name:'project-a',kind:'compose',daemon:'daemon-a',status:'stopped',linkedProjects:0,owned:true};
  const running = {...stopped,status:'running'};
  const stoppedAgain = {...stopped,status:'stopped'};
  vi.mocked(ListDockerInfrastructure)
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[stopped],composeAvailable:true}))
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[running],composeAvailable:true}))
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[stoppedAgain],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  fireEvent.click(await screen.findByRole('button',{name:'Start stack'}));
  fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button',{name:/Start/}));
  await waitFor(()=>expect(DockerComposeStackAction).toHaveBeenNthCalledWith(1,stopped,'start'));
  fireEvent.click(await screen.findByRole('button',{name:'Stop stack'}));
  fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button',{name:/Stop/}));
  await waitFor(()=>expect(DockerComposeStackAction).toHaveBeenNthCalledWith(2,running,'stop'));
  expect(await screen.findByRole('button',{name:'Start stack'})).toBeTruthy();
});

it('dismisses a Compose review without changing the stack', async () => {
  const stack = {id:'project-a',name:'project-a',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:0,owned:true};
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[stack],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  fireEvent.click(await screen.findByRole('button',{name:'Stop stack'}));
  fireEvent.click(await screen.findByRole('button',{name:/Cancel/i}));
  expect(DockerComposeStackAction).not.toHaveBeenCalled();
});

it('reports Compose action failure and refreshes inventory after success', async () => {
  const stack = {id:'project-a',name:'project-a',kind:'compose',daemon:'daemon-a',status:'running',linkedProjects:0,owned:true};
  vi.mocked(ListDockerInfrastructure)
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[stack],composeAvailable:true}))
    .mockResolvedValueOnce(new main.DockerInfrastructure({objects:[{...stack,status:'stopped'}],composeAvailable:true}));
  vi.mocked(DockerComposeStackAction).mockRejectedValueOnce(new Error('daemon refused action'));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  fireEvent.click(await screen.findByRole('button',{name:'Stop stack'}));
  const dialog = await screen.findByRole('alertdialog');
  fireEvent.click(within(dialog).getByRole('button',{name:/Stop/}));
  expect((await screen.findByRole('alert')).textContent).toContain('daemon refused action');
  expect(ListDockerInfrastructure).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole('alertdialog')).toBeNull();
  fireEvent.click(await screen.findByRole('button',{name:'Stop stack'}));
  const retryDialog = await screen.findByRole('alertdialog');
  fireEvent.click(within(retryDialog).getByRole('button',{name:/Stop/}));
  await waitFor(()=>expect(ListDockerInfrastructure).toHaveBeenCalledTimes(2));
  expect(await screen.findByRole('button',{name:'Start stack'})).toBeTruthy();
});

const snapshot = {logs:'fixture output',logsTruncated:false,logsUnavailable:false,statsAvailable:true,cpuPercent:12.5,memoryUsageBytes:1048576,memoryLimitBytes:134217728,configuredMemoryBytes:134217728,configuredNanoCPUs:500000000,configuredCPUQuota:0,configuredCPUPeriod:0,ports:[{containerPort:'80/tcp',hostIP:'127.0.0.1',hostPort:'8080'},{containerPort:'90/tcp',hostIP:'',hostPort:''}],mounts:[{type:'volume',source:'fixture-data',destination:'/data',readOnly:true}]};

it('confirms localized image and network removals with exact identity; cancel preserves selection', async () => {
  localStorage.setItem('lc-lang', 'id');
  const objects = [
    {id:'sha256:image-fixture',name:'fixture:local',kind:'image',daemon:'daemon-image',status:'unused',linkedProjects:0,owned:false},
    {id:'network-fixture-id',name:'fixture-network',kind:'network',daemon:'daemon-network',status:'unused',linkedProjects:0,owned:false},
  ];
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects,composeAvailable:true}));
  render(<LangProvider><Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()} /></LangProvider>);
  localStorage.removeItem('lc-lang');
  fireEvent.click(within(await screen.findByRole('row',{name:/fixture:local/})).getByRole('button',{name:'Hapus'}));
const imageReview = await screen.findByRole('alertdialog');
  expect(within(imageReview).getByText(/sha256:image-fixture.*daemon-image/)).toBeTruthy();
  expect(within(imageReview).getByRole('button',{name:'Hapus citra'})).toBeTruthy();
  fireEvent.click(within(imageReview).getByRole('button',{name:'Batal'}));
  expect(DockerResourceAction).not.toHaveBeenCalled();
  fireEvent.click(within(await screen.findByRole('row',{name:/fixture-network/})).getByRole('button',{name:'Hapus'}));
const networkReview = await screen.findByRole('alertdialog');
  expect(within(networkReview).getByText(/network-fixture-id.*daemon-network/)).toBeTruthy();
  fireEvent.click(within(networkReview).getByRole('button',{name:'Hapus jaringan'}));
  await waitFor(()=>expect(DockerResourceAction).toHaveBeenCalledWith(objects[1],'remove'));
});

it('confirms English image removal with exact identity; cancel preserves inventory', async () => {
  const image = {id:'sha256:english-image-full-id',name:'fixture:english',kind:'image',daemon:'daemon-english',status:'unused',linkedProjects:0,owned:false};
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[image],composeAvailable:true}));

  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()} />);

  fireEvent.click(within(await screen.findByRole('row',{name:/fixture:english/})).getByRole('button',{name:'Remove'}));
  const review = await screen.findByRole('alertdialog');
  expect(within(review).getByRole('heading',{name:'Remove image: fixture:english?'})).toBeTruthy();
  expect(within(review).getByText(/image.*sha256:english-image-full-id.*daemon-english/i)).toBeTruthy();
  fireEvent.click(within(review).getByRole('button',{name:'Cancel'}));
  expect(DockerResourceAction).not.toHaveBeenCalled();
  expect(screen.getByRole('row',{name:/fixture:english/})).toBeTruthy();
});
it('confirms owned abandoned container cleanup only after exact warning and confirmation', async () => {
  const container = {id:'abandoned-container-id',name:'abandoned-run',kind:'container',daemon:'daemon-cleanup',status:'running',linkedProjects:0,owned:true};
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[container],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  fireEvent.click(within(await screen.findByRole('row',{name:/abandoned-run/})).getByRole('button',{name:'Clean up abandoned run'}));
  const review = await screen.findByRole('alertdialog');
  expect(within(review).getByText('If this container has a matching PoorCloud receipt and no active owner, it will be stopped and removed. Changes inside the container will be lost. Images and volumes are kept.')).toBeTruthy();
  fireEvent.click(within(review).getByRole('button',{name:/Cancel/i}));
  expect(DockerContainerAction).not.toHaveBeenCalled();
  fireEvent.click(within(await screen.findByRole('row',{name:/abandoned-run/})).getByRole('button',{name:'Clean up abandoned run'}));
  fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button',{name:/Clean up abandoned run/i}));
  await waitFor(()=>expect(DockerContainerAction).toHaveBeenCalledWith(container,'cleanup'));
});

it('shows localized unavailable logs and read-only logs with quota CPU fallback', async () => {
  localStorage.setItem('lc-lang', 'id');
  const object = {id:'container-fixture-id',name:'fixture',kind:'container',daemon:'local-daemon',status:'running',linkedProjects:0,owned:false};
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[object],composeAvailable:true}));
  render(<LangProvider><Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()} /></LangProvider>);
  localStorage.removeItem('lc-lang');
  vi.mocked(ReadDockerContainerDetails).mockResolvedValueOnce(projects.DockerContainerDetails.createFrom({...snapshot,logsUnavailable:true,statsAvailable:false,configuredNanoCPUs:0,configuredCPUQuota:50000,configuredCPUPeriod:100000}));
  fireEvent.click(await screen.findByRole('button',{name:'Detail: fixture'}));
  expect(await screen.findByText('Log tidak tersedia')).toBeTruthy();
  expect(screen.getByText('0.50 inti')).toBeTruthy();
  expect(screen.queryByRole('textbox',{name:'Log kontainer terbaru'})).toBeNull();
  fireEvent.click(screen.getByRole('button',{name:'Tutup detail kontainer'}));
  vi.mocked(ReadDockerContainerDetails).mockResolvedValueOnce(projects.DockerContainerDetails.createFrom({...snapshot,configuredNanoCPUs:0,configuredCPUQuota:25000,configuredCPUPeriod:100000}));
  fireEvent.click(screen.getByRole('button',{name:'Detail: fixture'}));
  const logs = await screen.findByRole('textbox',{name:'Log kontainer terbaru'});
  expect(logs).toHaveProperty('readOnly',true);
  expect(logs).toHaveProperty('value','fixture output');
  expect(screen.getByText('127.0.0.1:8080 ke 80/tcp')).toBeTruthy();
  expect(screen.getByText(/fixture-data ke \/data/)).toBeTruthy();
  expect(screen.getByText('0.25 inti')).toBeTruthy();
});

it('loads read-only details on demand for the selected external container', async () => {
  const object = {id:'a'.repeat(64),name:'fixture',kind:'container',daemon:'local',status:'running',linkedProjects:1,owned:false};
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[object],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  vi.mocked(ReadDockerContainerDetails).mockResolvedValueOnce(projects.DockerContainerDetails.createFrom(snapshot));
  expect(ReadDockerContainerDetails).not.toHaveBeenCalled();
  fireEvent.click(await screen.findByRole('button',{name:'Details: fixture'}));
  const logs = await screen.findByRole('textbox', {name:'Recent container logs'});
  expect(logs).toHaveProperty('readOnly', true);
  expect(logs).toHaveProperty('value', 'fixture output');
  expect(screen.getByText('12.5%')).toBeTruthy();
  expect(screen.getByText(/127.0.0.1:8080/)).toBeTruthy();
  expect(screen.getByText('90/tcp (not published)')).toBeTruthy();
  expect(screen.getByText(/fixture-data.*\/data/)).toBeTruthy();
  expect(ReadDockerContainerDetails).toHaveBeenCalledWith(object);
  fireEvent.click(screen.getByRole('button',{name:'Close container details'}));
  expect(screen.queryByText('fixture output')).toBeNull();
  vi.mocked(ReadDockerContainerDetails).mockResolvedValueOnce(projects.DockerContainerDetails.createFrom({...snapshot,statsAvailable:false,logsUnavailable:true}));
  fireEvent.click(screen.getByRole('button',{name:'Details: fixture'}));
  expect(await screen.findByText('Logs unavailable')).toBeTruthy();
  expect(screen.getAllByText('Unavailable')).toHaveLength(2);
  expect(screen.queryByText('fixture output')).toBeNull();
});

it('requires a separate confirmation of native build context and Dockerfile', async () => {
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  const input = await screen.findByLabelText('Image reference');
  await waitFor(() => expect((input as HTMLInputElement).disabled).toBe(false));
  fireEvent.change(input,{target:{value:'fixture:local'}});
  fireEvent.click(screen.getByRole('button',{name:'Select build files'}));
  expect(await screen.findByText('/workspace/Dockerfile')).toBeTruthy();
  expect(screen.getByText('/workspace')).toBeTruthy();
  expect(screen.queryByText(/memory limit|cpu limit|cores/)).toBeNull();
  expect(screen.getByText(/Only build trusted Dockerfiles/)).toBeTruthy();
  expect(PickDockerBuild).toHaveBeenCalledWith('fixture:local');
  expect(StartDockerOperation).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button',{name:'Cancel review'}));
  await waitFor(()=>expect(DiscardDockerReview).toHaveBeenCalledWith('build-review'));
  expect(StartDockerOperation).not.toHaveBeenCalled();
  await waitFor(()=>expect((screen.getByRole('button',{name:'Select build files'}) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole('button',{name:'Select build files'}));
  fireEvent.click(await screen.findByRole('button',{name:'Confirm build'}));
  await waitFor(()=>expect(StartDockerOperation).toHaveBeenCalledWith('build-review'));
  fireEvent.click(await screen.findByRole('button',{name:'Cancel operation'}));
  await waitFor(()=>expect(CancelOperation).toHaveBeenCalledWith('docker-operation'));
});

it('warns about replacing a local tag and polls a confirmed pull', async () => {
  vi.mocked(GetOperation).mockResolvedValue(new operations.OperationState({id:'docker-operation',kind:'docker-pull',status:'succeeded'}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  const input = await screen.findByLabelText('Image reference');
  await waitFor(()=>expect((input as HTMLInputElement).disabled).toBe(false));
  fireEvent.change(input,{target:{value:'fixture:local'}});
  await waitFor(()=>expect((screen.getByRole('button',{name:'Review pull'}) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole('button',{name:'Review pull'}));
  expect(await screen.findByText('sha256:previous')).toBeTruthy();
  expect(ReviewDockerTransfer).toHaveBeenCalledWith('pull','fixture:local');
  expect(StartDockerOperation).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button',{name:'Confirm pull'}));
  await waitFor(()=>expect(StartDockerOperation).toHaveBeenCalledWith('pull-review'));
  expect(await screen.findByText('Docker operation completed.')).toBeTruthy();
});

it('discloses persistent volume creation without implying permissions', async () => {
  vi.mocked(ReviewDockerCreate).mockResolvedValueOnce(projects.DockerActionReview.createFrom({id:'volume-review',kind:'volume',name:'fixture-data',daemon:'local-daemon'}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  const name = await screen.findByLabelText('Name');
  await waitFor(()=>expect((name as HTMLInputElement).disabled).toBe(false));
  fireEvent.change(name,{target:{value:'fixture-data'}});
  fireEvent.click(screen.getByRole('button',{name:'Review creation'}));
  const review = await screen.findByLabelText('Docker action review');
  expect(within(review).getByText(/empty local-driver persistent volume/)).toBeTruthy();
  expect(within(review).getByText(/Creation is not reversible through this review/)).toBeTruthy();
  expect(within(review).getByText(/Volume removal is unsupported/)).toBeTruthy();
  expect(within(review).queryByText(/permission|access mode|read.only/)).toBeNull();
  expect(StartDockerOperation).not.toHaveBeenCalled();
});

it('discloses registry publication before uploading the reviewed local tag', async () => {
  vi.mocked(GetOperation).mockResolvedValue(new operations.OperationState({id:'docker-operation',kind:'docker-push',status:'succeeded'}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  const input = screen.getByLabelText('Image reference');
  const push = screen.getByRole('button',{name:'Review push'});
  fireEvent.change(input,{target:{value:'ghcr.io/team/fixture:local'}});
  await waitFor(()=>expect((push as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(push);
  expect(await screen.findByText(/contents may become public/)).toBeTruthy();
  expect(screen.getByText('ghcr.io/team/fixture:local')).toBeTruthy();
  expect(screen.getByText('ghcr.io')).toBeTruthy();
  expect(StartDockerOperation).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button',{name:'Confirm push'}));
  await waitFor(()=>expect(StartDockerOperation).toHaveBeenCalledWith('push-review'));
  expect(await screen.findByText('Docker operation completed.')).toBeTruthy();
});
