import { useEffect } from 'react';

export function canNavigate():boolean {
 return window.dispatchEvent(new Event('localcloud-before-navigate',{cancelable:true}));
}

export function useUnsavedNavigation(dirty:boolean) {
 useEffect(()=>{
 if(!dirty)return;
 const check=(event:Event)=>{if(!window.confirm('Discard unsaved changes and leave?'))event.preventDefault()};
 window.addEventListener('localcloud-before-navigate',check);
 return ()=>window.removeEventListener('localcloud-before-navigate',check);
 },[dirty]);
}
