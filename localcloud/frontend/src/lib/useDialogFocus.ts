import { useEffect, useRef, type RefObject } from 'react';

export function useDialogFocus(ref:RefObject<HTMLElement|null>,close:()=>void) {
 const closeRef=useRef(close);closeRef.current=close;
 useEffect(()=>{
 const previous=document.activeElement as HTMLElement|null;
 const dialog=ref.current;if(!dialog)return;
 const focusable=()=>Array.from(dialog.querySelectorAll<HTMLElement>('button:not(:disabled),input:not(:disabled),select:not(:disabled),textarea:not(:disabled),a[href],[tabindex="0"]'));
 focusable()[0]?.focus();
 const key=(event:KeyboardEvent)=>{
 if(event.key==='Escape'){event.preventDefault();closeRef.current();return}
 if(event.key!=='Tab')return;
 const elements=focusable();const first=elements[0],last=elements[elements.length-1];
 if(event.shiftKey&&document.activeElement===first){event.preventDefault();last?.focus()}
 else if(!event.shiftKey&&document.activeElement===last){event.preventDefault();first?.focus()}
 };
 dialog.addEventListener('keydown',key);
 return ()=>{dialog.removeEventListener('keydown',key);previous?.focus()};
 },[ref]);
}
