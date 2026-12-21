import { useEffect, useState } from 'react';
import { CancelOperation, DiscardDockerReview, DockerContainerAction, DockerResourceAction, GetOperation, ListDockerInfrastructure, PickDockerBuild, ReviewDockerCreate, ReviewDockerTransfer, SetDockerLink, StartDockerOperation } from '../../wailsjs/go/main/App';
import type { ProjectState } from '../types';
import type { main, projects } from '../../wailsjs/go/models';
import { ConfirmModal } from '../components/ConfirmModal';

const operationKey = 'poorcloud.infrastructure.operation';

export function Infrastructure({sidebarOpen, managed, onUpdated}: {sidebarOpen:boolean; managed:ProjectState[]; onUpdated:()=>Promise<void>}) {
  const [inventory, setInventory] = useState<main.DockerInfrastructure>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<{object:projects.DockerObject;action:string}>();
  const [projectID, setProjectID] = useState('');
  const [image, setImage] = useState('');
  const [resourceKind, setResourceKind] = useState('volume');
  const [resourceName, setResourceName] = useState('');
  const [review, setReview] = useState<projects.DockerActionReview>();
  const [operationID, setOperationID] = useState(() => sessionStorage.getItem(operationKey) || '');
  const [message, setMessage] = useState('');
  const [canceling, setCanceling] = useState(false);
  const project = managed.find(item=>item.projectID===projectID);
  const blocked = busy || !!operationID || !!review;

  const refresh = async () => {
    setBusy(true); setError('');
    try { setInventory(await ListDockerInfrastructure()); }
    catch(err) { setError(String(err)); setInventory(undefined); }
    finally { setBusy(false); }
  };
  useEffect(()=>{void refresh();},[]);
  useEffect(() => {
    if (!operationID) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const operation = await GetOperation(operationID);
        if (disposed) return;
        if (!['docker-build', 'docker-pull', 'docker-push', 'docker-volume', 'docker-network'].includes(operation.kind)) throw new Error('Operation is not a Docker Infrastructure operation.');
        if (operation.status === 'running') {
          timer = setTimeout(poll, 500);
          return;
        }
        sessionStorage.removeItem(operationKey);
        setOperationID(''); setCanceling(false);
        setMessage(operation.status === 'succeeded' ? 'Docker operation completed.' : operation.message || 'Docker operation did not complete. Check the refreshed inventory.');
        await refresh();
      } catch (err) {
        if (disposed) return;
        // Keep the cancellation handle if polling fails; a transient error
        // must not leave a running build with no way to cancel it.
        setError(String(err));
        if (String(err).includes(`operation ${operationID} not found`)) {
          sessionStorage.removeItem(operationKey);
          setOperationID(''); setCanceling(false);
          return;
        }
        timer = setTimeout(poll, 1500);
      }
    };
    void poll();
    return () => { disposed = true; clearTimeout(timer); };
  }, [operationID]);

  const updateLink = async (object:projects.DockerObject, linked:boolean) => {
    if (!project) return;
    setBusy(true); setError('');
    try { await SetDockerLink(project.projectID,object,linked); await Promise.all([onUpdated(),refresh()]); }
    catch(err) { setError(String(err)); setBusy(false); }
  };
  const apply = async () => {
    if (!pending) return;
    setPending(undefined); setBusy(true); setError('');
    try {
      if (pending.object.kind === 'container') await DockerContainerAction(pending.object,pending.action);
      else await DockerResourceAction(pending.object,pending.action);
      await refresh();
    } catch(err) { setError(String(err)); setBusy(false); }
  };
  const reviewAction = async (kind:string) => {
    setBusy(true); setError(''); setReview(undefined); setMessage('');
    try {
      const result = kind === 'build' ? await PickDockerBuild(image.trim()) : kind === 'create' ? await ReviewDockerCreate(resourceKind, resourceName.trim()) : await ReviewDockerTransfer(kind, image.trim());
      setReview(result || undefined);
    } catch(err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  const cancelReview = async () => {
    if (!review) return;
    setBusy(true); setError('');
    try { await DiscardDockerReview(review.id); setReview(undefined); }
    catch(err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  const confirmAction = async () => {
    if (!review) return;
    setBusy(true); setError(''); setReview(undefined);
    try {
      const operation = await StartDockerOperation(review.id);
      sessionStorage.setItem(operationKey, operation.id);
      setOperationID(operation.id);
    } catch(err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  const cancelOperation = async () => {
    setCanceling(true); setError('');
    try { await CancelOperation(operationID); }
    catch(err) { setError(String(err)); setCanceling(false); }
  };
  const objects = inventory?.objects ?? [];
  const actionLabel = pending?.action === 'cleanup' ? 'Remove abandoned container' : pending?.action === 'remove' ? `Remove ${pending.object.kind}` : pending?.action === 'stop' ? 'Stop' : 'Start';
  return <main className={`workspace ${sidebarOpen?'rail-open':''}`}><div className="page-frame space-y-4 text-sm">
    <header className="flex flex-wrap justify-between gap-3"><div><h1 className="text-2xl font-semibold">Infrastructure</h1><p className="text-muted">Local Docker inventory. Project stop removes only its own disposable containers; linked and external resources remain untouched.</p></div><button className="panel-button" disabled={busy} onClick={()=>void refresh()}>{busy?'Refreshing…':'Refresh'}</button></header>
    {error&&<p role="alert" className="rounded-lg border border-warn p-3 text-warn-fg">{error}. Native hosting does not require Docker.</p>}
    <section className="space-y-3 rounded-lg border border-line bg-surface p-3">
      <h2 className="font-semibold">Images and storage</h2>
      <p className="text-muted">Build from a local Dockerfile or transfer an image using Docker’s existing registry credentials. Scanning and starting projects never build, pull, or push.</p>
      <label className="flex flex-wrap items-center gap-2">Image reference<input className="panel-input min-w-0 flex-1" placeholder="repository:tag" value={image} disabled={blocked} onChange={e=>setImage(e.target.value)}/></label>
      <div className="flex flex-wrap gap-2">
        <button className="panel-button" disabled={blocked||!inventory||!image.trim()} onClick={()=>void reviewAction('build')}>Select build files</button>
        <button className="panel-button" disabled={blocked||!inventory||!image.trim()} onClick={()=>void reviewAction('pull')}>Review pull</button>
        <button className="panel-button" disabled={blocked||!inventory||!image.trim()} onClick={()=>void reviewAction('push')}>Review push</button>
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-line pt-3">
        <label className="flex items-center gap-2">Resource<select className="panel-input" value={resourceKind} disabled={blocked} onChange={e=>setResourceKind(e.target.value)}><option value="volume">Volume</option><option value="network">Network</option></select></label>
        <label className="flex min-w-0 flex-1 items-center gap-2">Name<input className="panel-input min-w-0 flex-1" value={resourceName} disabled={blocked} onChange={e=>setResourceName(e.target.value)}/></label>
        <button className="panel-button" disabled={blocked||!inventory||!resourceName.trim()} onClick={()=>void reviewAction('create')}>Review creation</button>
      </div>
      {review&&<div className="space-y-3 border-t border-line pt-3 [overflow-wrap:anywhere]" aria-label="Docker action review">
        <h3 className="font-semibold">Review {review.image ? review.kind : `new ${review.kind}`}</h3>
        <dl className="grid gap-1 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-x-4">
          <dt className="text-muted">Local daemon</dt><dd className="font-mono">{review.daemon}</dd>
          <dt className="text-muted">{review.image?'Image reference':'Name'}</dt><dd>{review.image||review.name}</dd>
          {review.kind==='build'&&<><dt className="text-muted">Build context</dt><dd>{review.context}</dd><dt className="text-muted">Dockerfile</dt><dd>{review.dockerfile}</dd><dt className="text-muted">Dockerfile SHA-256</dt><dd className="font-mono">{review.dockerfileSHA256}</dd></>}
          {review.previousImage&&<><dt className="text-muted">Current tag identity</dt><dd className="font-mono">{review.previousImage}</dd></>}
        </dl>
        {review.previousImage&&review.kind!=='push'&&<p className="text-warn-fg">This can replace an existing local image tag. Other applications may use this tag.</p>}
        {review.kind==='build'&&<p className="text-warn-fg">Only build trusted Dockerfiles. Docker sends the selected live context to the local daemon, executes build instructions and may access the network. Use the context-root .dockerignore to exclude secrets and unrelated files; Dockerfile-specific ignore files are not used here.</p>}
        {review.kind==='pull'&&<p className="text-muted">Docker will download the selected image from its registry to the reviewed local daemon.</p>}
        {review.kind==='push'&&<p className="text-warn-fg">Docker will upload this image to the named registry. Its contents may become public or replace a remote tag.</p>}
        {review.kind==='volume'&&<p className="text-muted">Creates an empty persistent volume; no container is started.</p>}
        {review.kind==='network'&&<p className="text-muted">Creates a Docker bridge network; no container is attached.</p>}
        <div className="flex flex-wrap gap-2"><button className="panel-button" disabled={busy} onClick={()=>void cancelReview()}>Cancel review</button><button className="rounded-lg bg-accent px-4 py-2 font-semibold text-on-accent disabled:opacity-50" disabled={busy} onClick={()=>void confirmAction()}>Confirm {review.image?review.kind:`create ${review.kind}`}</button></div>
      </div>}
      {operationID&&<div className="flex flex-wrap items-center gap-3 border-t border-line pt-3" role="status"><div className="flex-1"><p>{canceling?'Canceling Docker operation…':'Docker operation running…'}</p><p className="text-muted">Build and registry output is private. Cancellation may leave downloaded layers or build cache; check inventory for the outcome.</p></div><button className="panel-button" disabled={canceling} onClick={()=>void cancelOperation()}>Cancel operation</button></div>}
      {message&&<p role="status" className="text-muted">{message}</p>}
    </section>
    <section className="space-y-2 rounded-lg border border-line bg-surface p-3">
      <h2 className="font-semibold">Project links</h2>
      <p className="text-muted">Links do not start, stop, or transfer ownership of containers.</p>
      <label className="flex flex-wrap items-center gap-2">Project<select className="panel-input" value={projectID} onChange={e=>setProjectID(e.target.value)}><option value="">Select project</option>{managed.map(p=><option key={p.projectID} value={p.projectID}>{p.name}</option>)}</select></label>
      {project?.config?.dockerLinks?.map(link=><div key={`${link.daemon}/${link.containerID}`} className="flex flex-wrap items-center gap-2"><span>{link.name || link.containerID.slice(0,16)}</span><button type="button" className="panel-button" disabled={blocked} onClick={()=>void updateLink({id:link.containerID,name:link.name,daemon:link.daemon,kind:'container',status:'',linkedProjects:0,owned:false},false)}>Unlink</button></div>)}
    </section>
    {inventory&&!inventory.composeAvailable&&<p role="status" className="text-muted">Docker Compose unavailable. Container, image, volume and network inventory remains available.</p>}
    {inventory&&['container','image','volume','network',...(inventory.composeAvailable?['compose']:[])].map(kind=><section key={kind} className="rounded-lg border border-line bg-surface p-3">
      <h2 className="font-semibold capitalize">{kind==='compose'?'Compose stacks':`${kind}s`}</h2>
      {kind==='volume'&&<p className="text-muted">Volumes preserve data. Removal is unavailable because Docker identifies volumes by reusable names.</p>}
      <div className="overflow-x-auto"><table className="panel-table w-full"><thead><tr><th>Name</th><th>Identity</th><th>Status</th>{['container','image','network'].includes(kind)&&<th>Explicit actions</th>}</tr></thead><tbody>
        {objects.filter(object=>object.kind===kind).map(object=><tr key={`${object.id}:${object.name}`}>
          <th scope="row">{object.name}</th><td title={object.id} className="font-mono">{object.id.slice(0,16)}</td><td>{object.status||'—'}</td>
          {kind==='container'&&<td><div className="flex gap-2">
            <button type="button" disabled={blocked||object.linkedProjects>0||object.owned} className="panel-button" onClick={()=>setPending({object,action:'start'})}>Start</button>
            <button type="button" disabled={blocked||object.linkedProjects>0||object.owned} className="panel-button" onClick={()=>setPending({object,action:'stop'})}>Stop</button>
            {project&&!object.owned&&!project.config?.dockerLinks?.some(link=>link.daemon===object.daemon&&link.containerID===object.id)&&<button type="button" disabled={blocked} className="panel-button" onClick={()=>void updateLink(object,true)}>Link to project</button>}
            {object.owned&&<><span className="text-muted">PoorCloud owned</span><button type="button" className="panel-button" disabled={blocked||object.linkedProjects>0} onClick={()=>setPending({object,action:'cleanup'})}>Clean up abandoned run</button></>}
            {object.linkedProjects>0&&<span className="text-muted">{object.linkedProjects} linked</span>}
          </div></td>}
          {(kind==='image'||kind==='network')&&<td><button type="button" className="panel-button" disabled={blocked} onClick={()=>setPending({object, action:'remove'})}>Remove</button></td>}
        </tr>)}
      </tbody></table></div>
      {!objects.some(object=>object.kind===kind)&&<p className="text-muted py-2">No {kind==='compose'?'Compose stacks':`${kind}s`}</p>}
    </section>)}
    <ConfirmModal open={!!pending} title={`${actionLabel}: ${pending?.object.name??''}?`} body={pending?.action === 'cleanup' ? 'If this container has a matching PoorCloud receipt and no active owner, it will be stopped and removed. Changes inside the container will be lost. Images and volumes are kept.' : pending?.action === 'remove' ? `Remove this exact ${pending.object.kind} (${pending.object.id}) from daemon ${pending.object.daemon}? Other applications may depend on it. Docker will not force removal.` : 'This is a local Docker resource. Other projects or applications may depend on it.'} confirmLabel={actionLabel} onConfirm={()=>void apply()} onClose={()=>setPending(undefined)}/>
  </div></main>;
}
