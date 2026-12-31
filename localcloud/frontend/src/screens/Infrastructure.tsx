import { useEffect, useMemo, useState } from 'react';
import { CancelOperation, DiscardDockerReview, DockerComposeStackAction, DockerContainerAction, DockerResourceAction, GetOperation, ListDockerInfrastructure, PickDockerBuild, ReadDockerContainerDetails, ReviewDockerCreate, ReviewDockerTransfer, SetDockerLink, SetDockerLinkStartup, StartDockerOperation } from '../../wailsjs/go/main/App';
import type { ProjectState } from '../types';
import { indexDockerLinks } from '../lib/dockerLinks';
import type { main, projects } from '../../wailsjs/go/models';
import { useLang } from '../i18n';
import { ConfirmModal } from '../components/ConfirmModal';
import { DockerActionReview } from '../components/DockerActionReview';
import { ComposeStack } from '../components/ComposeStack';
import { ComposeLinks } from '../components/ComposeLinks';

const operationKey = 'poorcloud.infrastructure.operation';

const copy = {
  en: {
    portMapping: 'to',
removeNames: {image: 'image', network: 'network'},
headings: {container: 'Containers', image: 'Images', network: 'Networks', volume: 'Volumes', compose: 'Compose stacks'},
    title: 'Infrastructure', intro: 'Local Docker inventory. Project stop removes only its own disposable containers; linked and external resources remain untouched.', refresh: 'Refresh', refreshing: 'Refreshing…', imagesStorage: 'Images and storage', imageIntro: 'Build from a local Dockerfile or transfer an image using Docker’s existing registry credentials. Scanning and starting projects never build, pull, or push.', imageReference: 'Image reference', build: 'Select build files', reviewPull: 'Review pull', reviewPush: 'Review push', resource: 'Resource', volume: 'Volume', network: 'Network', name: 'Name', create: 'Review creation', operationCanceling: 'Canceling Docker operation…', operationRunning: 'Docker operation running…', operationPrivacy: 'Build and registry output is private. Cancellation may leave downloaded layers or build cache; check inventory for the outcome.', cancelOperation: 'Cancel operation', links: 'Project links', linkIntro: 'Links do not start, stop, or transfer ownership of containers.', project: 'Project', selectProject: 'Select project', unlink: 'Unlink', link: 'Link to project', owned: 'PoorCloud owned', cleanup: 'Clean up abandoned run', linked: 'linked', composeUnavailable: 'Docker Compose unavailable. Container, image, volume and network inventory remains available.', volumeIntro: 'Volumes preserve data. Removal is unavailable because Docker identifies volumes by reusable names.', identity: 'Identity', status: 'Status', actions: 'Explicit actions', details: 'Details', start: 'Start', stop: 'Stop', remove: 'Remove', noItems: (kind: string) => `No ${kind === 'compose' ? 'Compose stacks' : `${kind}s`}`, containerDetails: 'Container details', container: 'Container', refreshDetails: 'Refresh details', closeDetails: 'Close container details', loadingDetails: 'Loading container details…', cpu: 'CPU usage', memory: 'Memory usage / limit', cpuCap: 'Configured CPU cap', memoryCap: 'Configured memory cap', unavailable: 'Unavailable', noResourceCap: 'No explicit cap', cores: 'cores', ports: 'Container ports', noPorts: 'No container ports', notPublished: 'not published', mounts: 'Mounts', readOnly: 'read-only', readWrite: 'read/write', noMounts: 'No mounts', logs: 'Recent container logs', logsPrivacy: 'External logs may contain sensitive data. This snapshot is not stored by PoorCloud.', logsTruncated: 'Log output was truncated.', logsUnavailable: 'Logs unavailable', noLogs: 'No recent logs', cleanupBody: 'If this container has a matching PoorCloud receipt and no active owner, it will be stopped and removed. Changes inside the container will be lost. Images and volumes are kept.', removeBody: (kind: string, id: string, daemon: string) => `Remove this exact ${kind} (${id}) from daemon ${daemon}? Other applications may depend on it. Docker will not force removal.`, resourceBody: 'This is a local Docker resource. Other projects or applications may depend on it.', native: 'Native hosting does not require Docker.', startup: 'Start with project', dedicatedTo: 'Dedicated to: ', sharedBy: 'Shared by: ', disableStartup: 'Disable project startup', startupIntro: 'When you start this project, it starts this container too. Stopping the project leaves it running. Disable before sharing.', startupReview: (project: string, projectID: string, daemon: string, id: string) => `When you start this project, start this container too. Enabling this does not start it now. Stopping the project leaves it running. Disable before sharing. Project: ${project} (${projectID}). Daemon: ${daemon}. Container ID: ${id}.`,
  },
  id: {
    removeNames: {image: 'citra', network: 'jaringan'},
headings: {container: 'Kontainer', image: 'Citra', network: 'Jaringan', volume: 'Volume', compose: 'Stack Compose'},
    title: 'Infrastruktur', intro: 'Inventaris Docker lokal. Menghentikan proyek hanya menghapus kontainer sementara miliknya; sumber daya tertaut dan eksternal tetap utuh.', refresh: 'Muat ulang', refreshing: 'Memuat ulang…', imagesStorage: 'Citra dan penyimpanan', imageIntro: 'Bangun dari Dockerfile lokal atau transfer image menggunakan kredensial registry Docker yang sudah ada. Pemindaian dan proyek tidak pernah menjalankan build, pull, atau push.', imageReference: 'Referensi image', build: 'Pilih file build', reviewPull: 'Tinjau penarikan', reviewPush: 'Tinjau pengiriman', resource: 'Sumber daya', volume: 'Volume', network: 'Jaringan', name: 'Nama', create: 'Tinjau pembuatan', operationCanceling: 'Membatalkan operasi Docker…', operationRunning: 'Operasi Docker berjalan…', operationPrivacy: 'Output build dan registry bersifat privat. Pembatalan mungkin menyisakan layer yang diunduh atau cache build; periksa inventaris untuk mengetahui hasilnya.', cancelOperation: 'Batalkan operasi', links: 'Tautan proyek', linkIntro: 'Tautan tidak memulai, menghentikan, atau mengalihkan kepemilikan kontainer.', project: 'Proyek', selectProject: 'Pilih proyek', unlink: 'Lepaskan tautan', link: 'Tautkan ke proyek', owned: 'Dimiliki PoorCloud', cleanup: 'Bersihkan proses terbengkalai', linked: 'tertaut', composeUnavailable: 'Docker Compose tidak tersedia. Inventaris tetap tersedia: kontainer, citra, volume, dan jaringan.', volumeIntro: 'Volume menyimpan data. Penghapusan tidak tersedia karena Docker mengidentifikasi volume dengan nama yang dapat digunakan kembali.', identity: 'Identitas', status: 'Status', actions: 'Tindakan eksplisit', details: 'Detail', start: 'Mulai', stop: 'Hentikan', remove: 'Hapus', noItems: (kind: string) => kind === 'compose' ? 'Tidak ada stack Compose' : `Tidak ada ${kind === 'network' ? 'jaringan' : kind === 'container' ? 'kontainer' : kind === 'image' ? 'citra' : 'volume'}`, containerDetails: 'Detail kontainer', container: 'Kontainer', refreshDetails: 'Muat ulang detail', closeDetails: 'Tutup detail kontainer', loadingDetails: 'Memuat detail kontainer…', cpu: 'Penggunaan CPU', memory: 'Penggunaan / batas memori', cpuCap: 'Batas CPU terkonfigurasi', memoryCap: 'Batas memori terkonfigurasi', unavailable: 'Tidak tersedia', noResourceCap: 'Tidak ada batas eksplisit', cores: 'inti', ports: 'Port kontainer', noPorts: 'Tidak ada port kontainer', notPublished: 'tidak dipublikasikan', mounts: 'Mount', readOnly: 'hanya-baca', readWrite: 'baca/tulis', noMounts: 'Tidak ada mount', logs: 'Log kontainer terbaru', logsPrivacy: 'Log eksternal mungkin memuat data sensitif. PoorCloud tidak menyimpan cuplikan ini.', logsTruncated: 'Output log dipotong.', logsUnavailable: 'Log tidak tersedia', noLogs: 'Tidak ada log terbaru', portMapping: 'ke', cleanupBody: 'Jika kontainer ini memiliki tanda terima PoorCloud yang cocok dan tidak memiliki pemilik aktif, kontainer akan dihentikan dan dihapus. Perubahan di dalam kontainer akan hilang. Image dan volume tetap disimpan.', removeBody: (kind: string, id: string, daemon: string) => `Hapus ${kind} ini saja (${id}) dari daemon ${daemon}? Aplikasi lain mungkin bergantung padanya. Docker tidak akan memaksa penghapusan.`, resourceBody: 'Ini adalah sumber daya Docker lokal. Proyek atau aplikasi lain mungkin bergantung padanya.', native: 'Hosting native tidak memerlukan Docker.', startup: 'Mulai bersama proyek', dedicatedTo: 'Khusus untuk: ', sharedBy: 'Dibagikan oleh: ', disableStartup: 'Nonaktifkan startup proyek', startupIntro: 'Saat Anda memulai proyek ini, kontainer ini juga dimulai. Menghentikan proyek tidak menghentikan kontainer ini. Nonaktifkan sebelum berbagi.', startupReview: (project: string, projectID: string, daemon: string, id: string) => `Saat Anda memulai proyek ini, kontainer ini juga dimulai. Mengaktifkan opsi ini tidak langsung memulainya. Menghentikan proyek tidak menghentikan kontainer ini. Nonaktifkan sebelum berbagi. Proyek: ${project} (${projectID}). Daemon: ${daemon}. ID kontainer: ${id}.`,
  },
};

const infrastructureKinds = (composeAvailable: boolean): (keyof typeof copy.en.headings)[] => {
  const kinds: (keyof typeof copy.en.headings)[] = ['container', 'image', 'volume', 'network'];
  if (composeAvailable) kinds.push('compose');
  return kinds;
};
function getActionCopy(text: typeof copy.en | typeof copy.id, pending?: {object:projects.DockerObject; action:string}) {
  if (!pending) return {label: text.start, body: ''};
  switch (pending.action) {
    case 'cleanup': return {label: text.cleanup, body: text.cleanupBody};
    case 'remove': {
      const kind = pending.object.kind;
      const name = kind === 'image' || kind === 'network' ? text.removeNames[kind] : kind;
      return {label: `${text.remove} ${name}`, body: text.removeBody(name, pending.object.id, pending.object.daemon)};
    }
    case 'stop': return {label: text.stop, body: text.resourceBody};
    default: return {label: text.start, body: text.resourceBody};
  }
}

export function Infrastructure({sidebarOpen, managed, onUpdated}: {sidebarOpen:boolean; managed:ProjectState[]; onUpdated:()=>Promise<void>}) {
  const { lang } = useLang();
  const text = lang === 'id' ? copy.id : copy.en;
  const [inventory, setInventory] = useState<main.DockerInfrastructure>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<{object:projects.DockerObject;action:string}>();
  const [startupReview, setStartupReview] = useState<{projectID:string;projectName:string;object:projects.DockerObject}>();
  const [composeBusy, setComposeBusy] = useState(false);
  const [projectID, setProjectID] = useState('');
  const [image, setImage] = useState('');
  const [resourceKind, setResourceKind] = useState('volume');
  const [resourceName, setResourceName] = useState('');
  const [review, setReview] = useState<projects.DockerActionReview>();
  const [operationID, setOperationID] = useState(() => sessionStorage.getItem(operationKey) || '');
  const [message, setMessage] = useState('');
  const [canceling, setCanceling] = useState(false);
  const [detail, setDetail] = useState<{object:projects.DockerObject; data?:projects.DockerContainerDetails; error?:string}>();
  const readDetails = async (object:projects.DockerObject) => {
    const request = {object};
    setDetail(request);
    try {
      const data = await ReadDockerContainerDetails(object);
      setDetail(current=>current === request ? {object,data} : current);
    } catch (err) {
      setDetail(current=>current === request ? {object,error:String(err)} : current);
    }
  };
  const project = managed.find(item=>item.projectID===projectID);
  const selectableProjects = useMemo(() => {
    const unique = new Map<string, string>();
    for (const item of managed) if (!unique.has(item.projectID)) unique.set(item.projectID, item.name);
    const nameCounts = new Map<string, number>();
    for (const name of unique.values()) nameCounts.set(name, (nameCounts.get(name) ?? 0) + 1);
    return [...unique].map(([projectID, name]) => ({projectID, name, displayName: nameCounts.get(name)! > 1 ? `${name} (${projectID})` : name}));
  }, [managed]);
  const blocked = busy || !!operationID || !!review;

  const refresh = async () => {
    setBusy(true); setError(''); setDetail(undefined);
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

  const updateStartup = async (targetProjectID: string, object: projects.DockerObject, enabled: boolean) => {
    setBusy(true); setError('');
    try { await SetDockerLinkStartup(targetProjectID, object, enabled); await Promise.all([onUpdated(), refresh()]); }
    catch (err) { setError(String(err)); setBusy(false); }
  };
  const confirmStartup = async () => {
    if (!startupReview) return;
    const { projectID: reviewedProjectID, object } = startupReview;
    setStartupReview(undefined);
    await updateStartup(reviewedProjectID, object, true);
  };
  const updateLink = async (targetProjectID: string, object:projects.DockerObject, linked:boolean) => {
    setBusy(true); setError('');
    try { await SetDockerLink(targetProjectID,object,linked); await Promise.all([onUpdated(),refresh()]); }
    catch(err) { setError(String(err)); setBusy(false); }
  };
  const approveComposeLinks = (targetProjectID: string, stack: projects.DockerObject, startup: boolean) => startup
    ? updateStartup(targetProjectID, stack, true)
    : updateLink(targetProjectID, stack, true);
  const composeAction = async (object: projects.DockerObject, action: 'start' | 'stop') => {
    setComposeBusy(true); setError('');
    try {
      await DockerComposeStackAction(object, action);
      await refresh();
    } catch (err) { setError(String(err)); }
    finally { setComposeBusy(false); }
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
const {label: actionLabel, body: actionBody} = getActionCopy(text, pending);
const linkedProjects = useMemo(() => indexDockerLinks(managed).byDaemon, [managed]);
const containersByDaemon = useMemo(() => {
  const result = new Map<string, Map<string, projects.DockerObject>>();
  for (const object of objects) if (object.kind === 'container') {
    let byID = result.get(object.daemon);
    if (!byID) result.set(object.daemon, byID = new Map());
    byID.set(object.id, object);
  }
  return result;
}, [objects]);
const disambiguateProjectNames = (registeredConsumers: ReadonlyMap<string, string>) => {
  const nameCounts = new Map<string, number>();
  for (const name of registeredConsumers.values()) nameCounts.set(name, (nameCounts.get(name) ?? 0) + 1);
  return [...registeredConsumers].map(([id, name]) => nameCounts.get(name)! > 1 ? `${name} (${id})` : name);
};
  return <main className={`workspace ${sidebarOpen?'rail-open':''}`}><div className="page-frame space-y-4 text-sm">
    <header className="flex flex-wrap justify-between gap-3"><div><h1 className="text-2xl font-semibold">{text.title}</h1><p className="text-muted">{text.intro}</p></div><button className="panel-button" disabled={busy} onClick={()=>void refresh()}>{busy ? text.refreshing : text.refresh}</button></header>
    {error&&<p role="alert" className="rounded-lg border border-warn p-3 text-warn-fg">{error}. {text.native}</p>}
    <section className="space-y-3 rounded-lg border border-line bg-surface p-3">
      <h2 className="font-semibold">{text.imagesStorage}</h2>
      <p className="text-muted">{text.imageIntro}</p>
      <label className="flex flex-wrap items-center gap-2">{text.imageReference}<input className="panel-input min-w-0 flex-1" placeholder="repository:tag" value={image} disabled={blocked} onChange={e=>setImage(e.target.value)}/></label>
      <div className="flex flex-wrap gap-2">
        <button className="panel-button" disabled={blocked||!inventory||!image.trim()} onClick={()=>void reviewAction('build')}>{text.build}</button>
        <button className="panel-button" disabled={blocked||!inventory||!image.trim()} onClick={()=>void reviewAction('pull')}>{text.reviewPull}</button>
        <button className="panel-button" disabled={blocked||!inventory||!image.trim()} onClick={()=>void reviewAction('push')}>{text.reviewPush}</button>
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-line pt-3">
        <label className="flex items-center gap-2">{text.resource}<select className="panel-input" value={resourceKind} disabled={blocked} onChange={e=>setResourceKind(e.target.value)}><option value="volume">{text.volume}</option><option value="network">{text.network}</option></select></label>
        <label className="flex min-w-0 flex-1 items-center gap-2">{text.name}<input className="panel-input min-w-0 flex-1" value={resourceName} disabled={blocked} onChange={e=>setResourceName(e.target.value)}/></label>
        <button className="panel-button" disabled={blocked||!inventory||!resourceName.trim()} onClick={()=>void reviewAction('create')}>{text.create}</button>
      </div>
      {review&&<DockerActionReview review={review} busy={busy} onCancel={()=>void cancelReview()} onConfirm={()=>void confirmAction()}/>}
      {operationID&&<div className="flex flex-wrap items-center gap-3 border-t border-line pt-3" role="status"><div className="flex-1"><p>{canceling ? text.operationCanceling : text.operationRunning}</p><p className="text-muted">{text.operationPrivacy}</p></div><button className="panel-button" disabled={canceling} onClick={()=>void cancelOperation()}>{text.cancelOperation}</button></div>}
      {message&&<p role="status" className="text-muted">{message}</p>}
    </section>
    <section className="space-y-2 rounded-lg border border-line bg-surface p-3">
      <h2 className="font-semibold">{text.links}</h2>
      <p className="text-muted">{text.linkIntro}</p>
      <label className="flex flex-wrap items-center gap-2">{text.project}<select className="panel-input" value={projectID} onChange={e=>setProjectID(e.target.value)}><option value="">{text.selectProject}</option>{selectableProjects.map(p=><option key={p.projectID} value={p.projectID}>{p.displayName}</option>)}</select></label>
      {project?.config?.dockerLinks?.map(link=><div key={`${link.daemon}/${link.containerID}`} className="flex flex-wrap items-center gap-2"><span>{link.name || link.containerID.slice(0,16)}</span><span className="break-all font-mono text-xs">{link.containerID}</span>{link.startWithProject&&<button type="button" className="panel-button" disabled={blocked} onClick={()=>void updateStartup(project.projectID,{id:link.containerID,name:link.name,daemon:link.daemon,kind:'container',status:'',linkedProjects:0,owned:false},false)}>{text.disableStartup}</button>}<button type="button" className="panel-button" disabled={blocked} onClick={()=>void updateLink(project.projectID,{id:link.containerID,name:link.name,daemon:link.daemon,kind:'container',status:'',linkedProjects:0,owned:false},false)}>{text.unlink}</button></div>)}
      {project&&<p className="text-muted">{text.startupIntro}</p>}
    </section>
    {inventory&&!inventory.composeAvailable&&<p role="status" className="text-muted">{text.composeUnavailable}</p>}
    {inventory&&infrastructureKinds(inventory.composeAvailable).map(kind=><section key={kind} className="rounded-lg border border-line bg-surface p-3">
<h2 className="font-semibold">{text.headings[kind]}</h2>
      {kind==='volume'&&<p className="text-muted">{text.volumeIntro}</p>}
      {kind==='compose' ? objects.filter(object=>object.kind==='compose').map(object=><div key={`${object.daemon}:${object.id}`}><ComposeStack stack={object} busy={blocked||composeBusy} onAction={composeAction}/>{project&&<ComposeLinks stack={object} project={project} members={containersByDaemon.get(object.daemon) ?? new Map()} busy={blocked||composeBusy} onApprove={approveComposeLinks}/>}</div>) : null}
      {kind!=='compose'&&<div className="overflow-x-auto"><table className="panel-table w-full"><thead><tr><th>{text.name}</th><th>{text.identity}</th><th>{text.status}</th>{['container','image','network'].includes(kind)&&<th>{text.actions}</th>}</tr></thead><tbody>
        {objects.filter(object=>object.kind===kind).map(object=>{
          const registeredConsumers = kind === 'container' ? linkedProjects.get(object.daemon)?.get(object.id) : undefined;
          const linkedProjectIDs = object.linkedProjectIDs;
const verifiedConsumers = registeredConsumers !== undefined
&& registeredConsumers.size === object.linkedProjects
&& linkedProjectIDs !== undefined
&& linkedProjectIDs.length === object.linkedProjects
&& new Set(linkedProjectIDs).size === linkedProjectIDs.length
&& linkedProjectIDs.every(id => registeredConsumers.has(id));
const linkedNames = verifiedConsumers && registeredConsumers ? disambiguateProjectNames(registeredConsumers) : [];
          const selectedLink = project?.config?.dockerLinks?.find(link=>link.daemon===object.daemon&&link.containerID===object.id);
return <tr key={`${object.id}:${object.name}`}>
          <th scope="row">{object.name}</th><td title={object.id} className="font-mono">{object.id.slice(0,16)}</td><td>{object.status||'—'}</td>
          {kind==='container'&&<td><div className="flex flex-wrap gap-2">
            {!object.owned&&<button type="button" aria-label={`${text.details}: ${object.name}`} className="panel-button" disabled={blocked} onClick={()=>void readDetails(object)}>{text.details}</button>}
            <button type="button" disabled={blocked||object.linkedProjects>0||object.owned} className="panel-button" onClick={()=>setPending({object,action:'start'})}>{text.start}</button>
            <button type="button" disabled={blocked||object.linkedProjects>0||object.owned} className="panel-button" onClick={()=>setPending({object,action:'stop'})}>{text.stop}</button>
            {project&&!object.owned&&!selectedLink&&<button type="button" disabled={blocked} className="panel-button" onClick={()=>void updateLink(project.projectID,object,true)}>{text.link}</button>}
            {object.owned&&<><span className="text-muted">{text.owned}</span><button type="button" className="panel-button" disabled={blocked||object.linkedProjects>0} onClick={()=>setPending({object,action:'cleanup'})}>{text.cleanup}</button></>}
            {object.linkedProjects>0&&<span className="text-muted">{object.linkedProjects} {text.linked}</span>}
            {linkedNames.length>0&&<span className="text-muted">{linkedNames.length === 1 ? text.dedicatedTo : text.sharedBy}{linkedNames.join(', ')}</span>}
            {project&&!object.owned&&verifiedConsumers&&object.linkedProjects===1&&selectedLink&&!selectedLink.startWithProject&&registeredConsumers?.has(project.projectID)&&<button type="button" disabled={blocked} className="panel-button" onClick={()=>setStartupReview({projectID:project.projectID,projectName:project.name,object})}>{text.startup}</button>}
          </div></td>}
          {(kind==='image'||kind==='network')&&<td><button type="button" className="panel-button" disabled={blocked} onClick={()=>setPending({object, action:'remove'})}>{text.remove}</button></td>}
        </tr>})}
      </tbody></table></div>}
      {!objects.some(object=>object.kind===kind)&&<p className="text-muted py-2">{text.noItems(kind)}</p>}
    {kind==='container'&&detail&&<section className="space-y-3 border-t border-line mt-3 pt-3" aria-label={text.containerDetails}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold break-all">{text.container}: {detail.object.name}</h2>
        <div className="flex flex-wrap gap-2"><button className="panel-button" disabled={!detail.data&&!detail.error} onClick={()=>void readDetails(detail.object)}>{text.refreshDetails}</button><button className="panel-button" onClick={()=>setDetail(undefined)}>{text.closeDetails}</button></div>
      </div>
      <p className="break-all text-muted font-mono">{detail.object.id}</p>
      {detail.error ? <p role="alert" className="text-warn-fg">{detail.error}</p> : !detail.data ? <p role="status" className="text-muted">{text.loadingDetails}</p> : <>
        <dl className="grid gap-2 sm:grid-cols-2">
          <div><dt className="text-muted">{text.cpu}</dt><dd>{detail.data.statsAvailable?`${detail.data.cpuPercent.toFixed(1)}%`:text.unavailable}</dd></div>
          <div><dt className="text-muted">{text.memory}</dt><dd>{detail.data.statsAvailable?`${(detail.data.memoryUsageBytes/1048576).toFixed(1)} / ${(detail.data.memoryLimitBytes/1048576).toFixed(1)} MiB`:text.unavailable}</dd></div>
          <div><dt className="text-muted">{text.cpuCap}</dt><dd>{detail.data.configuredNanoCPUs>0?`${detail.data.configuredNanoCPUs/1e9} ${text.cores}`:detail.data.configuredCPUQuota>0&&detail.data.configuredCPUPeriod>0?`${(detail.data.configuredCPUQuota/detail.data.configuredCPUPeriod).toFixed(2)} ${text.cores}`:text.noResourceCap}</dd></div>
          <div><dt className="text-muted">{text.memoryCap}</dt><dd>{detail.data.configuredMemoryBytes>0?`${(detail.data.configuredMemoryBytes/1048576).toFixed(1)} MiB`:text.noResourceCap}</dd></div>
        </dl>
        <h3 className="font-semibold">{text.ports}</h3>
        {detail.data.ports?.length ? <ul className="space-y-1">{detail.data.ports.map(port=><li key={`${port.hostIP}:${port.hostPort}:${port.containerPort}`} className="break-all font-mono">{port.hostPort ? `${port.hostIP.includes(':')?'['+port.hostIP+']':port.hostIP}:${port.hostPort} ${text.portMapping} ${port.containerPort}` : `${port.containerPort} (${text.notPublished})`}</li>)}</ul>:<p className="text-muted">{text.noPorts}</p>}
        <h3 className="font-semibold">{text.mounts}</h3>
        {detail.data.mounts?.length ? <ul className="space-y-1">{detail.data.mounts.map(mount=><li className="break-all" key={mount.destination}>{mount.type}: {mount.source} {text.portMapping} {mount.destination} ({mount.readOnly?text.readOnly:text.readWrite})</li>)}</ul>:<p className="text-muted">{text.noMounts}</p>}
        <h3 className="font-semibold">{text.logs}</h3>
        <p className="text-muted">{text.logsPrivacy}</p>
        {detail.data.logsTruncated&&<p role="status" className="text-warn-fg">{text.logsTruncated}</p>}
        {detail.data.logsUnavailable?<p className="text-muted">{text.logsUnavailable}</p>:<textarea readOnly rows={8} className="max-h-64 min-h-32 w-full resize-y overflow-auto whitespace-pre-wrap break-all rounded-lg bg-bg p-3 font-mono text-xs" aria-label={text.logs} value={detail.data.logs||text.noLogs}/>}
      </>}
    </section>}
    </section>)}
    <ConfirmModal open={!!pending} title={`${actionLabel}: ${pending?.object.name??''}?`} body={actionBody} confirmLabel={actionLabel} onConfirm={()=>void apply()} onClose={()=>setPending(undefined)}/>
    <ConfirmModal open={!!startupReview} title={`${text.startup}: ${startupReview?.object.name??''}?`} body={startupReview ? text.startupReview(startupReview.projectName, startupReview.projectID, startupReview.object.daemon, startupReview.object.id) : ''} confirmLabel={text.startup} onConfirm={()=>void confirmStartup()} onClose={()=>setStartupReview(undefined)}/>
  </div></main>;
}
