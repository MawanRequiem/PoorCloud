import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { CancelOperation, DiscardDockerReview, GetOperation, PickDockerBuild, ReviewDockerTransfer, ReviewDockerCreate, StartDockerOperation, ListDockerInfrastructure, ReadDockerContainerDetails } from '../../wailsjs/go/main/App';
import { Infrastructure } from './Infrastructure';
import { main, operations, projects } from '../../wailsjs/go/models';

vi.mock('../../wailsjs/go/main/App', () => ({
  ListDockerInfrastructure: vi.fn(async () => ({objects:[],composeAvailable:true})),
  DockerContainerAction: vi.fn(), DockerResourceAction: vi.fn(), SetDockerLink: vi.fn(),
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
  vi.mocked(GetOperation).mockResolvedValue(new operations.OperationState({id:'docker-operation',kind:'docker-build',status:'running'}));
});

const snapshot = {logs:'fixture output',logsTruncated:false,logsUnavailable:false,statsAvailable:true,cpuPercent:12.5,memoryUsageBytes:1048576,memoryLimitBytes:134217728,configuredMemoryBytes:134217728,configuredNanoCPUs:500000000,configuredCPUQuota:0,configuredCPUPeriod:0,ports:[{containerPort:'80/tcp',hostIP:'127.0.0.1',hostPort:'8080'},{containerPort:'90/tcp',hostIP:'',hostPort:''}],mounts:[{type:'volume',source:'fixture-data',destination:'/data',readOnly:true}]};

it('loads read-only details on demand for the selected external container', async () => {
  const object = {id:'a'.repeat(64),name:'fixture',kind:'container',daemon:'local',status:'running',linkedProjects:1,owned:false};
  vi.mocked(ListDockerInfrastructure).mockResolvedValueOnce(new main.DockerInfrastructure({objects:[object],composeAvailable:true}));
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  vi.mocked(ReadDockerContainerDetails).mockResolvedValueOnce(projects.DockerContainerDetails.createFrom(snapshot));
  expect(ReadDockerContainerDetails).not.toHaveBeenCalled();
  fireEvent.click(await screen.findByRole('button',{name:'Details: fixture'}));
  expect(await screen.findByText('fixture output')).toBeTruthy();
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
