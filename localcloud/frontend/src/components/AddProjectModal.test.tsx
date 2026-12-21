import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { SaveApplication, SaveComposeImport, StartApplication } from '../../wailsjs/go/main/App';
import { LangProvider } from '../i18n';
import { AddProjectModal } from './AddProjectModal';

vi.mock('../../wailsjs/runtime/runtime', () => ({OnFileDrop: vi.fn(), OnFileDropOff: vi.fn()}));
vi.mock('../../wailsjs/go/main/App', () => ({
  PickDirectory: vi.fn(async () => '/workspace'),
  PickComposeImport: vi.fn(async () => '/workspace/compose.yaml'),
  ReviewComposeImport: vi.fn(async () => [{serviceID:'web',image:'sha256:fixture',argv:['node','server.js'],fingerprint:'reviewed'}]),
  SaveComposeImport: vi.fn(async () => 'docker-project'),
  ScanApplication: vi.fn(async () => ({name:'API',rootDir:'/workspace',services:[{
    serviceID:'api',rootDir:'/workspace',role:'backend',runtime:'node',port:8080,
    recipe:{id:'node-package',devScript:'dev'}, devCommand:{executable:'npm',args:['run','dev']},
  }]})),
  SaveApplication: vi.fn(async () => 'p'),
  StartApplication: vi.fn(),
}));

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.setItem('lc-lang', 'en');
});

it('reviews manifest recipes without submitting a conflicting command or launching on save', async () => {
  const prototype = HTMLDialogElement.prototype;
  const original = Object.getOwnPropertyDescriptor(prototype, 'showModal');
  Object.defineProperty(prototype, 'showModal', {configurable: true, value(this: HTMLDialogElement) { this.open = true; }});
  try {
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.click(screen.getByRole('button',{name:'Browse folders'}));
    fireEvent.click(await screen.findByRole('button',{name:'Review configuration'}));
    expect(screen.getByText('api: node-package dev')).toBeTruthy();
    fireEvent.click(screen.getByRole('button',{name:'Save only'}));
    await waitFor(()=>expect(SaveApplication).toHaveBeenCalledWith('/workspace',expect.objectContaining({services:[expect.objectContaining({recipe:expect.objectContaining({id:'node-package'}),devCommand:undefined})]})));
    expect(StartApplication).not.toHaveBeenCalled();
  } finally {
    if (original) Object.defineProperty(prototype, 'showModal', original);
    else Reflect.deleteProperty(prototype, 'showModal');
  }
});

it('saves a reviewed Compose service without launching', async () => {
  const previous = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal');
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {configurable:true,value(this:HTMLDialogElement){this.open=true;}});
  try {
    render(<LangProvider><AddProjectModal open onComplete={vi.fn()} onClose={vi.fn()}/></LangProvider>);
    fireEvent.click(screen.getByRole('button',{name:'Import Docker Compose'}));
    fireEvent.change(await screen.findByLabelText('Compose service'),{target:{value:'web'}});
    fireEvent.click(screen.getByRole('button',{name:'Review configuration'}));
    expect(await screen.findByText('["node","server.js"]')).toBeTruthy();
    fireEvent.click(screen.getByRole('button',{name:'Save only'}));
    await waitFor(()=>expect(SaveComposeImport).toHaveBeenCalledWith('/workspace/compose.yaml', [expect.objectContaining({
      runtimeKind:'docker', docker:expect.objectContaining({selectedService:'web',reviewFingerprint:'reviewed'}),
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
    fireEvent.change(screen.getByLabelText('Deployment'),{target:{value:'command'}});
    fireEvent.change(screen.getByLabelText('Build executable'),{target:{value:'compiler'}});
    fireEvent.change(screen.getByRole('group',{name:'Build command'}).querySelector('textarea')!,{target:{value:'--out\npath with spaces'}});
    fireEvent.change(screen.getByLabelText('Production executable'),{target:{value:'server'}});
    fireEvent.click(screen.getByRole('button',{name:'Review configuration'}));
    expect(screen.getByText('api: ["compiler","--out","path with spaces"] / ["server"]')).toBeTruthy();
    expect(StartApplication).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button',{name:'Approve build and private launch'}));
    await waitFor(()=>expect(StartApplication).toHaveBeenCalledWith('p'));
    expect(SaveApplication).toHaveBeenCalledWith('/workspace',expect.objectContaining({services:[expect.objectContaining({previewKind:'command',buildCommand:expect.objectContaining({executable:'compiler',args:['--out','path with spaces']}),previewCommand:expect.objectContaining({executable:'server'}),devCommand:undefined})]}));
  } finally {
    if (previous) Object.defineProperty(HTMLDialogElement.prototype,'showModal',previous);
    else Reflect.deleteProperty(HTMLDialogElement.prototype,'showModal');
  }
});
