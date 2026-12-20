import { expect,it,vi } from 'vitest';
import { mergeLogs } from './LogTerminal';
vi.mock('../../wailsjs/go/main/App',()=>({GetProjectLogs:vi.fn()}));
vi.mock('../../wailsjs/runtime/runtime',()=>({EventsOn:vi.fn()}));
it('merges overlapping history and live batches without losing newer records',()=>{
 const entry=(seq:number)=>({seq,raw:`line ${seq}`,timestamp:'12:00:00'});
 expect(mergeLogs([entry(1),entry(2)],[entry(2),entry(3)]).map(e=>e.seq)).toEqual([1,2,3]);
 expect(mergeLogs([entry(2),entry(3)],[entry(1),entry(2)]).map(e=>e.seq)).toEqual([1,2,3]);
});
