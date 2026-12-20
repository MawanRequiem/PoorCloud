import { afterEach, vi } from 'vitest';
import { cleanup } from '@testing-library/react';
afterEach(cleanup);
// Isolate persisted browser preferences from Node's experimental Web Storage.
const values = new Map<string,string>();
const storage: Storage = {
 get length(){return values.size}, clear:()=>values.clear(),
 getItem:key=>values.get(key)??null, key:index=>[...values.keys()][index]??null,
 removeItem:key=>{values.delete(key)},setItem:(key,value)=>{values.set(key,String(value))},
};
vi.stubGlobal('localStorage',storage);
Object.defineProperty(window,'matchMedia',{writable:true,value:vi.fn().mockImplementation(() => ({matches:false,addEventListener:vi.fn(),removeEventListener:vi.fn()}))});
