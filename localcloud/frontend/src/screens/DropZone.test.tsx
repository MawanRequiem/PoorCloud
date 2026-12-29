import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { LangProvider } from '../i18n';
import { DropZone } from './DropZone';
import { DownloadBunPortable, PickDirectory, ScanProject } from '../../wailsjs/go/main/App';
import { EventsOn, OnFileDrop, OnFileDropOff } from '../../wailsjs/runtime/runtime';

vi.mock('../../wailsjs/go/main/App', () => ({
  ScanProject: vi.fn().mockResolvedValue({ name: 'app', version: '1.0.0', scripts: {}, dependencies: {}, devCommand: 'dev', defaultPort: 3000, framework: 'vite', manifestFingerprint: '', hasNode: true, nodeVersion: '', hasBun: true, bunVersion: '', projectPath: '/project' }),
  PickDirectory: vi.fn(),
  DownloadBunPortable: vi.fn().mockResolvedValue(undefined),
}));
vi.mock('../../wailsjs/runtime/runtime', () => ({
  EventsOn: vi.fn(() => vi.fn()),
  OnFileDrop: vi.fn(),
  OnFileDropOff: vi.fn(),
}));

const renderDropZone = (onScanned = vi.fn()) => {
  localStorage.setItem('lc-lang', 'en');
  return { onScanned, ...render(<LangProvider><DropZone onScanned={onScanned} /></LangProvider>) };
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(ScanProject).mockResolvedValue({ name: 'app', version: '1.0.0', scripts: {}, dependencies: {}, devCommand: 'dev', defaultPort: 3000, framework: 'vite', manifestFingerprint: '', hasNode: true, nodeVersion: '', hasBun: true, bunVersion: '', projectPath: '/project' });
});

it('submits a trimmed path exactly once', async () => {
  renderDropZone();
  fireEvent.change(screen.getByLabelText('Project folder path'), { target: { value: '  /work/app  ' } });
  fireEvent.submit(screen.getByLabelText('Project folder path').closest('form')!);
  await waitFor(() => expect(ScanProject).toHaveBeenCalledTimes(1));
  expect(ScanProject).toHaveBeenCalledWith('/work/app');
});

it('scans a directory selected in the browse dialog', async () => {
  vi.mocked(PickDirectory).mockResolvedValue('/chosen/project');
  renderDropZone();
  fireEvent.click(screen.getByRole('button', { name: 'Browse for folder' }));
  await waitFor(() => expect(ScanProject).toHaveBeenCalledTimes(1));
  expect(ScanProject).toHaveBeenCalledWith('/chosen/project');
});

it('does not scan when the browse dialog is canceled', async () => {
  vi.mocked(PickDirectory).mockResolvedValue('');
  renderDropZone();
  fireEvent.click(screen.getByRole('button', { name: 'Browse for folder' }));
  await waitFor(() => expect(PickDirectory).toHaveBeenCalledTimes(1));
  expect(ScanProject).not.toHaveBeenCalled();
});

it('registers dropped-file handling and unregisters it on unmount', () => {
  const view = renderDropZone();
  expect(OnFileDrop).toHaveBeenCalledTimes(1);
  expect(OnFileDrop).toHaveBeenCalledWith(expect.any(Function), true);
  view.unmount();
  expect(OnFileDropOff).toHaveBeenCalledTimes(1);
});
