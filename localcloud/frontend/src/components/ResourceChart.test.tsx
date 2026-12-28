import { act, render, screen } from '@testing-library/react';
import { beforeEach, expect, it, vi } from 'vitest';
import { ResourceChart } from './ResourceChart';
import { EventsOn } from '../../wailsjs/runtime/runtime';

vi.mock('../../wailsjs/runtime/runtime', () => ({ EventsOn: vi.fn(() => () => {}) }));
vi.mock('recharts', () => ({
  AreaChart: ({children}: {children: React.ReactNode}) => <div>{children}</div>,
  Area: () => null,
  ReferenceLine: () => null,
  XAxis: () => null,
  YAxis: () => null,
  Tooltip: () => null,
  ResponsiveContainer: ({children}: {children: React.ReactNode}) => <div>{children}</div>,
}));

let emit: ((data: unknown) => void) | undefined;
beforeEach(() => {
  emit = undefined;
  vi.mocked(EventsOn).mockImplementation((_event, callback) => {
    emit = callback;
    return () => {};
  });
});

it('ignores unavailable and unrelated-project RAM samples', () => {
  render(<ResourceChart type="ram" limit={2048} projectID="pair" title="RAM" limitLabel="2048MB limit" />);
  act(() => emit?.({projectID:'other',ramMB:512,cpuPercent:0,timestamp:1}));
  act(() => emit?.({projectID:'pair',ramMB:0,cpuPercent:0,ramAvailable:false,timestamp:2}));
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('RAM: — MB, 2048MB limit');
  act(() => emit?.({projectID:'pair',ramMB:0,cpuPercent:0,ramAvailable:true,timestamp:3}));
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('RAM: 0.0 MB, 2048MB limit');
});

it('keeps unknown CPU samples out and shows known enforcement status', () => {
  render(<ResourceChart type="cpu" limit={175} projectID="pair" title="CPU" limitLabel="175% limit" limitsStatus="partial" />);
  act(() => emit?.({projectID:'pair',ramMB:0,cpuPercent:0,cpuAvailable:false,timestamp:1}));
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('CPU: — %, 175% limit');
  expect(screen.getByText('Limits: partial')).toBeTruthy();
  act(() => emit?.({projectID:'pair',ramMB:0,cpuPercent:0,cpuAvailable:true,timestamp:2}));
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('CPU: 0.0 %, 175% limit');
});
it('ignores resource samples from a previous run', () => {
  render(<ResourceChart type="ram" limit={2048} projectID="pair" runID="current" title="RAM" limitLabel="2048MB limit" />);
  act(() => emit?.({projectID:'pair',runID:'previous',ramMB:512,cpuPercent:0,ramAvailable:true,timestamp:1}));
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('RAM: — MB, 2048MB limit');
  act(() => emit?.({projectID:'pair',runID:'current',ramMB:0,cpuPercent:0,ramAvailable:true,timestamp:2}));
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('RAM: 0.0 MB, 2048MB limit');
});
it('clears history and ignores late samples when the run changes', () => {
  const view = render(<ResourceChart type="ram" limit={2048} projectID="pair" runID="first" title="RAM" limitLabel="2048MB limit" />);
  const oldEmit = emit;
  act(() => oldEmit?.({projectID:'pair',runID:'first',ramMB:512,cpuPercent:0,ramAvailable:true,timestamp:1}));
  view.rerender(<ResourceChart type="ram" limit={2048} projectID="pair" runID="second" title="RAM" limitLabel="2048MB limit" />);
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('RAM: — MB, 2048MB limit');
  act(() => oldEmit?.({projectID:'pair',runID:'first',ramMB:768,cpuPercent:0,ramAvailable:true,timestamp:2}));
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('RAM: — MB, 2048MB limit');
  act(() => emit?.({projectID:'pair',runID:'second',ramMB:0,cpuPercent:0,ramAvailable:true,timestamp:3}));
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('RAM: 0.0 MB, 2048MB limit');
});
