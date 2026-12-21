import { useEffect, useState } from 'react';
import { DockerContainerAction, ListDockerInfrastructure, SetDockerLink } from '../../wailsjs/go/main/App';
import type { ProjectState } from '../types';
import type { main, projects } from '../../wailsjs/go/models';
import { ConfirmModal } from '../components/ConfirmModal';

export function Infrastructure({sidebarOpen,managed,onUpdated}:{sidebarOpen:boolean;managed:ProjectState[];onUpdated:()=>Promise<void>}) {
  const [inventory,setInventory]=useState<main.DockerInfrastructure>();
  const [error,setError]=useState('');
  const [busy,setBusy]=useState(false);
  const [pending,setPending]=useState<{object:projects.DockerObject;action:string}>();
  const [projectID,setProjectID]=useState('');
  const project=managed.find(item=>item.projectID===projectID);
  const updateLink=async(object:projects.DockerObject, linked:boolean)=>{
    if(!project)return;
    setBusy(true);setError('');
    try{await SetDockerLink(project.projectID,object,linked);await Promise.all([onUpdated(),refresh()]);}
    catch(err){setError(String(err));setBusy(false);}
  };
  const refresh=async()=>{
    setBusy(true);setError('');
    try{setInventory(await ListDockerInfrastructure());}catch(err){setError(String(err));setInventory(undefined);}finally{setBusy(false);}
  };
  useEffect(()=>{void refresh();},[]);
  const apply=async()=>{
    if(!pending)return;
    setPending(undefined);setBusy(true);setError('');
    try{await DockerContainerAction(pending.object,pending.action);await refresh();}catch(err){setError(String(err));setBusy(false);}
  };
  const objects = inventory?.objects ?? [];
  const actionLabel = pending?.action === 'cleanup' ? 'Remove abandoned container' : pending?.action === 'stop' ? 'Stop' : 'Start';
  return <main className={`workspace ${sidebarOpen?'rail-open':''}`}><div className="page-frame space-y-4 text-sm">
    <header className="flex flex-wrap justify-between gap-3"><div><h1 className="text-2xl font-semibold">Infrastructure</h1><p className="text-muted">Local Docker inventory. Project stop removes only its own disposable containers; linked and external resources remain untouched.</p></div><button className="panel-button" disabled={busy} onClick={()=>void refresh()}>{busy?'Refreshing…':'Refresh'}</button></header>
    {error&&<p role="alert" className="rounded-lg border border-warn p-3 text-warn-fg">{error}. Native hosting does not require Docker.</p>}
    <section className="space-y-2 rounded-lg border border-line bg-surface p-3">
      <h2 className="font-semibold">Project links</h2>
      <p className="text-muted">Links do not start, stop, or transfer ownership of containers.</p>
      <label className="flex flex-wrap items-center gap-2">Project<select className="panel-input" value={projectID} onChange={e=>setProjectID(e.target.value)}><option value="">Select project</option>{managed.map(p=><option key={p.projectID} value={p.projectID}>{p.name}</option>)}</select></label>
      {project?.config?.dockerLinks?.map(link=><div key={`${link.daemon}/${link.containerID}`} className="flex flex-wrap items-center gap-2"><span>{link.name || link.containerID.slice(0,16)}</span><button type="button" className="panel-button" disabled={busy} onClick={()=>void updateLink({id:link.containerID,name:link.name,daemon:link.daemon,kind:'container',status:'',linkedProjects:0,owned:false},false)}>Unlink</button></div>)}
    </section>
    {inventory&&!inventory.composeAvailable&&<p role="status" className="text-muted">Docker Compose unavailable. Container, image, volume and network inventory remains available.</p>}
    {inventory&&['container','image','volume','network',...(inventory.composeAvailable?['compose']:[])].map(kind=><section key={kind} className="rounded-lg border border-line bg-surface p-3"><h2 className="font-semibold capitalize">{kind==='compose'?'Compose stacks':`${kind}s`}</h2><div className="overflow-x-auto"><table className="panel-table w-full"><thead><tr><th>Name</th><th>Identity</th><th>Status</th>{kind==='container'&&<th>Explicit actions</th>}</tr></thead><tbody>{objects.filter(object=>object.kind===kind).map(object=><tr key={`${object.id}:${object.name}`}><th scope="row">{object.name}</th><td title={object.id} className="font-mono">{object.id.slice(0,16)}</td><td>{object.status||'—'}</td>{kind==='container'&&<td><div className="flex gap-2"><button type="button" disabled={busy||object.linkedProjects>0||object.owned} className="panel-button" onClick={()=>setPending({object,action:'start'})}>Start</button><button type="button" disabled={busy||object.linkedProjects>0||object.owned} className="panel-button" onClick={()=>setPending({object,action:'stop'})}>Stop</button>{project&&!object.owned&&!project.config?.dockerLinks?.some(link=>link.daemon===object.daemon&&link.containerID===object.id)&&<button type="button" disabled={busy} className="panel-button" onClick={()=>void updateLink(object,true)}>Link to project</button>}{object.owned&&<><span className="text-muted">PoorCloud owned</span><button type="button" className="panel-button" disabled={busy||object.linkedProjects>0} onClick={()=>setPending({object,action:'cleanup'})}>Clean up abandoned run</button></>}{object.linkedProjects>0&&<span className="text-muted">{object.linkedProjects} linked</span>}</div></td>}</tr>)}</tbody></table></div>{!objects.some(object=>object.kind===kind)&&<p className="text-muted py-2">No {kind==='compose'?'Compose stacks':`${kind}s`}</p>}</section>)}
    <ConfirmModal open={!!pending} title={`${actionLabel}: ${pending?.object.name??''}?`} body={pending?.action === 'cleanup' ? 'If this container has a matching PoorCloud receipt and no active owner, it will be stopped and removed. Changes inside the container will be lost. Images and volumes are kept.' : 'This is a local Docker resource. Other projects or applications may depend on it.'} confirmLabel={actionLabel} onConfirm={()=>void apply()} onClose={()=>setPending(undefined)}/>
  </div></main>;
}
