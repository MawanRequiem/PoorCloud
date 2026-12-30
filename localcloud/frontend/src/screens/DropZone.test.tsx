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

const renderDropZone = (onScanned = vi.fn(), locale = 'en') => {
  localStorage.setItem('lc-lang', locale);
  return { onScanned, ...render(<LangProvider><DropZone onScanned={onScanned} /></LangProvider>) };
};

beforeEach(() => {
  vi.clearAllMocks();
});

it('submits project path using the Indonesian accessible label', async () => {
  const previousLocale = localStorage.getItem('lc-lang');
  renderDropZone(vi.fn(), 'id');
  const pathInput = screen.getByLabelText('Lokasi folder proyek');
  fireEvent.change(pathInput, { target: { value: '/work/app' } });
  fireEvent.submit(pathInput.closest('form')!);
  await waitFor(() => expect(ScanProject).toHaveBeenCalledTimes(1));
  expect(ScanProject).toHaveBeenCalledWith('/work/app');
  if (previousLocale === null) localStorage.removeItem('lc-lang');
  else localStorage.setItem('lc-lang', previousLocale);
});

it('submits trimmed path exactly once', async () => {
  renderDropZone();
  fireEvent.change(screen.getByLabelText('Project folder path'), { target: { value: ' /work/app ' } });
  fireEvent.submit(screen.getByLabelText('Project folder path').closest('form')!);
  await waitFor(() => expect(ScanProject).toHaveBeenCalledTimes(1));
  expect(ScanProject).toHaveBeenCalledWith('/work/app');
});

it('prevents duplicate scans while a scan is pending', async () => {
  const scanResult = { name: 'app', version: '1.0.0', scripts: {}, dependencies: {}, devCommand: 'dev', defaultPort: 3000, framework: 'vite', manifestFingerprint: '', hasNode: true, nodeVersion: '', hasBun: true, bunVersion: '', projectPath: '/work/app' };
  const { promise, resolve: resolveScan } = Promise.withResolvers<typeof scanResult>();
  vi.mocked(ScanProject).mockReturnValue(promise);
  const { onScanned } = renderDropZone();
  fireEvent.change(screen.getByLabelText('Project folder path'), { target: { value: '/work/app' } });
  const submit = screen.getByRole('button', { name: /scan/i });

  fireEvent.click(submit);
  expect(ScanProject).toHaveBeenCalledTimes(1);
  expect((submit as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(submit.closest('form')!);
  expect(ScanProject).toHaveBeenCalledTimes(1);

  resolveScan(scanResult);
  await waitFor(() => expect(onScanned).toHaveBeenCalledWith(scanResult));
  expect((submit as HTMLButtonElement).disabled).toBe(false);
});

it('uses the selected directory', async () => {
  renderDropZone();
  vi.mocked(PickDirectory).mockResolvedValue('/chosen/project');
  fireEvent.click(screen.getByRole('button', { name: /browse/i }));
  await waitFor(() => expect(ScanProject).toHaveBeenCalledTimes(1));
  expect(ScanProject).toHaveBeenCalledWith('/chosen/project');
});

it('does not scan when directory selection is cancelled', () => {
  renderDropZone();
  vi.mocked(PickDirectory).mockResolvedValue('');
  fireEvent.click(screen.getByRole('button', { name: /browse/i }));
  expect(PickDirectory).toHaveBeenCalledTimes(1);
  expect(ScanProject).not.toHaveBeenCalled();
});

it('registers and removes the file-drop handler', () => {
  const { unmount } = renderDropZone();
  expect(OnFileDrop).toHaveBeenCalledTimes(1);
  expect(OnFileDrop).toHaveBeenCalledWith(expect.any(Function), expect.anything());
  unmount();
  expect(OnFileDropOff).toHaveBeenCalledTimes(1);
});
