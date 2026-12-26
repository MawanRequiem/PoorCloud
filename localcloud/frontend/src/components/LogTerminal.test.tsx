import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { GetProjectLogs } from '../../wailsjs/go/main/App';
import { LogTerminal, mergeLogs } from './LogTerminal';

vi.mock('../../wailsjs/go/main/App', () => ({ GetProjectLogs: vi.fn() }));
vi.mock('../../wailsjs/runtime/runtime', () => ({ EventsOn: () => () => {} }));

it('exports masked history with its source even when search hides the line', async () => {
  vi.mocked(GetProjectLogs).mockResolvedValueOnce([
    { seq: 1, timestamp: 0, serviceId: 'api', runId: 'run', text: 'token=[REDACTED]' },
  ]);
  const create = vi.fn<(blob: Blob) => string>(() => 'blob:logs');
  const originalURL = URL;
  globalThis.URL = Object.assign(class extends URL {}, { createObjectURL: create, revokeObjectURL: vi.fn() });
  const download = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
  try {
    render(<LogTerminal projectIDs={['p']} names={new Map([['p', 'Project']])} />);
    await screen.findByText('token=[REDACTED]');
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'unmatched' } });
    fireEvent.click(screen.getByRole('button', { name: 'Download .log' }));
    expect(download).toHaveBeenCalledOnce();
    const blob = create.mock.calls[0][0];
    const { promise, resolve, reject } = Promise.withResolvers<string>();
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = () => reject(reader.error);
    reader.readAsText(blob);
    const text = await promise;
    expect(text).toMatch(/^\[.*\] \[Project \/ api\] token=\[REDACTED\]$/);
  } finally {
    download.mockRestore();
    globalThis.URL = originalURL;
  }
});
it('merges overlapping history and live batches without losing newer records',()=>{
 const entry=(seq:number)=>({seq,raw:`line ${seq}`,timestamp:'12:00:00'});
 expect(mergeLogs([entry(1),entry(2)],[entry(2),entry(3)]).map(e=>e.seq)).toEqual([1,2,3]);
 expect(mergeLogs([entry(2),entry(3)],[entry(1),entry(2)]).map(e=>e.seq)).toEqual([1,2,3]);
});
