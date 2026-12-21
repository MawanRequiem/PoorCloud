import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { CancelOperation, DiscardDockerReview, GetOperation, PickDockerBuild, ReviewDockerPull, StartDockerOperation } from '../../wailsjs/go/main/App';
import { Infrastructure } from './Infrastructure';
import { operations } from '../../wailsjs/go/models';

vi.mock('../../wailsjs/go/main/App', () => ({
  ListDockerInfrastructure: vi.fn(async () => ({objects:[],composeAvailable:true})),
  DockerContainerAction: vi.fn(), DockerResourceAction: vi.fn(), SetDockerLink: vi.fn(),
  PickDockerBuild: vi.fn(async () => ({id:'build-review', kind:'build', image:'fixture:local', context:'/workspace', dockerfile:'/workspace/Dockerfile', dockerfileSHA256:'reviewed-digest', daemon:'local-daemon'})),
  ReviewDockerPull: vi.fn(async () => ({id:'pull-review',kind:'pull', image:'fixture:local',daemon:'local-daemon',previousImage:'sha256:previous'})),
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

it('requires a separate confirmation of native build context and Dockerfile', async () => {
  render(<Infrastructure sidebarOpen={false} managed={[]} onUpdated={vi.fn()}/>);
  const input = await screen.findByLabelText('Image reference');
  await waitFor(() => expect((input as HTMLInputElement).disabled).toBe(false));
  fireEvent.change(input,{target:{value:'fixture:local'}});
  fireEvent.click(screen.getByRole('button',{name:'Select build files'}));
  expect(await screen.findByText('/workspace/Dockerfile')).toBeTruthy();
  expect(screen.getByText('/workspace')).toBeTruthy();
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
  expect(ReviewDockerPull).toHaveBeenCalledWith('fixture:local');
  expect(StartDockerOperation).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button',{name:'Confirm pull'}));
  await waitFor(()=>expect(StartDockerOperation).toHaveBeenCalledWith('pull-review'));
  expect(await screen.findByText('Docker operation completed.')).toBeTruthy();
});
