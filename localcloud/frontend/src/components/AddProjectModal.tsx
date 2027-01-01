import { useEffect, useRef, useState } from 'react';
import { X } from 'lucide-react';
import { CloneApplication, ListConnections, ListRuntimeCandidates, LoadConfig, PickComposeImport, PickDirectory, PickImportService, ReviewComposeImport, ScanApplication, SaveApplication, SaveComposeImport, StartApplication } from '../../wailsjs/go/main/App';
import { OnFileDrop, OnFileDropOff } from '../../wailsjs/runtime/runtime';
import { projects, type core, type scanner } from '../../wailsjs/go/models';
import { useDialogFocus } from '../lib/useDialogFocus';
import { useLang } from '../i18n';
import { RuntimeSelection, runtimeChoice, useRuntimeInventory } from './RuntimeSelection';
import { GatewaySettings } from './GatewaySettings';

interface Props {
  open: boolean;
  onComplete: () => void;
  onClose: () => void;
  onViewProject?: (id: string) => void;
}

export function AddProjectModal({open, ...props}: Props) {
  return open ? <ImportDialog {...props} /> : null;
}

function withRole(service: projects.ServiceConfig, role: string) {
  return { role, previewKind: role === 'backend' && service.previewKind === 'static' ? '' : service.previewKind };
}

function supportsProduction(service: Pick<projects.ServiceConfig, 'recipe' | 'buildCommand' | 'previewCommand'>) {
  return service.recipe?.id === 'go' || !!(service.recipe?.buildScript && service.recipe.previewScript) || !!(service.buildCommand && service.previewCommand);
}

function reviewCommand(service: projects.ServiceConfig) {
  if (service.recipe?.id === 'go') {
    if (service.previewKind === 'command') return `go build ${service.recipe.goPackage} / run built executable`;
    return `go run ${service.recipe.goPackage}`;
  }
  if (service.recipe) {
    let scripts: (string | undefined)[];
    if (service.previewKind) scripts = [service.recipe.buildScript];
    else scripts = [service.recipe.devScript];
    if (service.previewKind === 'command') scripts.push(service.recipe.previewScript);
    return `${service.recipe.id} ${scripts.filter(Boolean).join(' / ')}`;
  }
  let commands: (projects.StructuredCommand | undefined)[];
  if (service.previewKind === 'static') commands = [service.buildCommand];
  else if (service.previewKind === 'command') commands = [service.buildCommand, service.previewCommand];
  else commands = [service.devCommand];
  return commands.filter(command => command !== undefined).map(command => JSON.stringify([command.executable, ...(command.args ?? [])])).join(' / ');
}


function serviceDraft(candidate: scanner.ServiceCandidate, defaults?: {memoryMB?: number; cpuCores?: number; runtime?: 'node' | 'bun'}) {
  return projects.ServiceConfig.createFrom({
    ...candidate, devCommand: candidate.recipe ? undefined : candidate.devCommand,
    buildCommand: candidate.recipe ? undefined : candidate.buildCommand,
    previewCommand: candidate.recipe ? undefined : candidate.previewCommand,
    previewKind: candidate.previewKind === 'static' && candidate.role !== 'backend' && (candidate.recipe?.buildScript || candidate.buildCommand) ? 'static' : candidate.previewKind === 'command' && supportsProduction(candidate) ? 'command' : '',
    runtime: candidate.recipe?.id === 'node-package' && candidate.runtime === 'node' && defaults?.runtime ? defaults.runtime : candidate.runtime,
    runtimeKind: 'native', bindAddress: '127.0.0.1', memoryMB: defaults?.memoryMB ?? 512, cpuCores: defaults?.cpuCores ?? 1,
    health: {path: '/', expectedStatus: 200, startupSeconds: 45},
  });
}

function ImportDialog({onComplete, onClose, onViewProject}: Omit<Props, 'open'>) {
  const {lang, t} = useLang();
  const text = (en: string, id: string) => lang === 'id' ? id : en;
  const dialog = useRef<HTMLDialogElement>(null);
  const [root, setRoot] = useState('');
  const [repository, setRepository] = useState('');
  const [branch, setBranch] = useState('main');
  const [scan, setScan] = useState<scanner.ApplicationScanResult>();
  const runtimeInventory = useRuntimeInventory(!!scan);
  const [compose, setCompose] = useState('');
  const [dockerReview, setDockerReview] = useState<Record<string, projects.DockerReview>>();
  const [services, setServices] = useState<projects.ServiceConfig[]>([]);
  const [backendEndpoint, setBackendEndpoint] = useState(() => projects.BackendEndpointConfig.createFrom({mode:'local',gatewayMode:'direct',apiPrefix:'/api'}));
  const [importDefaults, setImportDefaults] = useState<{memoryMB?: number; cpuCores?: number; runtime?: 'node' | 'bun'}>();
  const [busy, setBusy] = useState(false);
  const [review, setReview] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState('');
  const [connections, setConnections] = useState<core.ProviderConnection[]>();
  const [vercel, setVercel] = useState({connectionID: '', projectID: '', teamID: '', envKey: 'NEXT_PUBLIC_API_URL'});
  const backendOnly = services.length === 1 && services[0].role === 'backend';
  const linked = backendOnly && !!vercel.connectionID;
  useDialogFocus(dialog, () => { if (!busy) onClose(); });
  useEffect(() => { dialog.current?.showModal(); }, []);

  const dockerDraft = (path: string, role: string, port: number) => projects.ServiceConfig.createFrom({
    serviceID: role, role, runtimeKind: 'docker', runtime: 'custom', port, bindAddress: '127.0.0.1',
    memoryMB: 512, cpuCores: 1, health: {path: '/', expectedStatus: 200, startupSeconds: 45},
    docker: {authorizedComposePaths: [path], selectedService: '', declaredContainerPort: 8080},
  });
  const pickCompose = async () => {
    setBusy(true);
    setError('');
    try {
      const path = await PickComposeImport();
      if (!path) return;
      setCompose(path);
      setServices([dockerDraft(path, 'web', 8080)]);
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  const reviewCompose = async () => {
    setBusy(true);
    setError('');
    try {
      const reviews = await ReviewComposeImport(compose, services);
      setDockerReview(Object.fromEntries(reviews.map(entry => [entry.serviceID, entry])));
    }
    catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  const saveCompose = async (launch: boolean) => {
    if (!dockerReview || busy) return;
    setBusy(true);
    setError('');
    try {
      const id = saved || await SaveComposeImport(compose, services.map(service => projects.ServiceConfig.createFrom({
        ...service, docker: {...service.docker, reviewFingerprint: dockerReview[service.serviceID].fingerprint},
      })));
      setSaved(id);
      if (launch) await StartApplication(id);
      onComplete();
      onViewProject?.(id);
      onClose();
    } catch (err) {
      setError(String(err));
      if (!saved) setDockerReview(undefined);
      onComplete();
    } finally { setBusy(false); }
  };

  const openScan = async (result: scanner.ApplicationScanResult) => {
    let defaults: {memoryMB?: number; cpuCores?: number; runtime?: 'node' | 'bun'} | undefined;
    try {
      const [config, candidates] = await Promise.allSettled([LoadConfig(), ListRuntimeCandidates()]);
      const saved = config.status === 'fulfilled' ? config.value?.defaultRunConfig : undefined;
      const runtime = localStorage.getItem('lc-default-runtime');
      const available = candidates.status === 'fulfilled' ? candidates.value ?? [] : [];
      const preferred = runtime === 'node' || runtime === 'bun' ? runtime : undefined;
      defaults = {
        memoryMB: Number.isInteger(saved?.memoryMB) && saved?.memoryMB !== undefined && saved.memoryMB >= 256 && saved.memoryMB <= 1048576 ? saved.memoryMB : undefined,
        cpuCores: Number.isFinite(saved?.cpuCores) && saved?.cpuCores !== undefined && saved.cpuCores >= 0.25 && saved.cpuCores <= 128 ? saved.cpuCores : undefined,
        runtime: available.some(candidate => candidate.product === preferred) ? preferred : undefined,
      };
    } catch {
      defaults = undefined;
    }
    setImportDefaults(defaults);
    setRoot(result.rootDir);
    setScan(result);
    setReview(false);
    setServices(result.services.map(service => serviceDraft(service, defaults)));
  };
  const clone = async () => {
    setBusy(true);
    setError('');
    try {
      const result = await CloneApplication(repository.trim(), branch.trim());
      if (result) await openScan(result);
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };

  const discover = async (browse: boolean, dropped?: string) => {
    setBusy(true);
    setError('');
    try {
      const folder = dropped || (browse ? await PickDirectory() : root.trim());
      if (!folder) return;
      await openScan(await ScanApplication(folder));
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  useEffect(() => {
    if (scan || compose || busy) return;
    OnFileDrop((_x, _y, paths) => { if (paths[0]) void discover(false, paths[0]); }, true);
    return () => OnFileDropOff();
  }, [scan, compose, busy]);
  const addService = async () => {
    setBusy(true);
    setError('');
    try {
      const extra = await PickImportService();
      if (!extra) return;
      const next = serviceDraft(extra.services[0], importDefaults);
      const first = services[0];
      if (next.rootDir === first.rootDir) throw new Error(text('Choose a different service folder.', 'Pilih folder layanan yang berbeda.'));
      const firstRole = first.role === 'backend' ? 'backend' : 'frontend';
      const secondRole = firstRole === 'backend' ? 'frontend' : 'backend';
      const port = next.port === first.port ? (first.port === 65535 ? 65534 : first.port + 1) : next.port;
      setServices([
        projects.ServiceConfig.createFrom({...first, ...withRole(first, firstRole), serviceID:firstRole}),
        projects.ServiceConfig.createFrom({...next, ...withRole(next, secondRole), serviceID:secondRole, port}),
      ]);
      setReview(false);
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };

  const save = async (launch: boolean) => {
    if (!scan || !services.length || busy) return;
    setBusy(true);
    setError('');
    try {
      const id = saved || await SaveApplication(scan.rootDir, projects.ProjectConfig.createFrom({
        services: services.map(service => service.recipe ? service : projects.ServiceConfig.createFrom({
          ...service,
          devCommand: service.devCommand?.executable.trim() ? service.devCommand : undefined,
          buildCommand: service.buildCommand?.executable.trim() ? service.buildCommand : undefined,
          previewCommand: service.previewCommand?.executable.trim() ? service.previewCommand : undefined,
        })),
        publishing:{mode:linked?'temporary':'off',target:backendOnly?'api':'site'},
        backendEndpoint:services.some(service=>service.role==='backend') ? backendEndpoint : undefined,
        frontend:linked?{...vercel,target:'preview',requestMode:'browser',autoSync:false}:undefined,
      }));
      setSaved(id);
      if (launch) await StartApplication(id);
      onComplete();
      onViewProject?.(id);
      onClose();
    } catch (err) { setError(String(err)); onComplete(); }
    finally { setBusy(false); }
  };
  const update = (index: number, patch: Partial<projects.ServiceConfig>) => {
    setReview(false);
    setDockerReview(undefined);
    setServices(old => old.map((s,i) => i===index ? projects.ServiceConfig.createFrom({...s,...patch}) : s));
  };
  const totals = services.reduce((sum,s)=>({cpu:sum.cpu+s.cpuCores,ram:sum.ram+s.memoryMB}),{cpu:0,ram:0});
  const requiresBuild = services.some(s => !!s.previewKind);
  return <dialog ref={dialog} aria-label={t.addProject} className="fixed inset-0 m-auto max-h-[92vh] w-[calc(100%-2rem)] max-w-3xl overflow-y-auto scroll-pt-20 rounded-xl border border-line bg-surface p-0 text-sm text-fg backdrop:bg-black/45" onCancel={e=>{e.preventDefault();if(!busy)onClose();}}>
    <header className="sticky top-0 z-10 flex items-center justify-between border-b border-line bg-surface p-4">
      <h2 className="text-lg font-semibold">{t.addProject}</h2><button type="button" className="panel-icon" aria-label={t.close} disabled={busy} onClick={onClose}><X size={18}/></button>
    </header>
    <div className="space-y-4 p-4 sm:p-6">
      {!scan && !compose && <form className="space-y-3" style={{'--wails-drop-target':'drop'} as React.CSSProperties} onSubmit={e=>{e.preventDefault();void discover(false);}}>
        <p className="text-muted">{text('Choose the folder with your app, API, or both. Scanning won’t run any commands.', 'Pilih folder aplikasi, API, atau keduanya. Pemindaian tidak menjalankan perintah apa pun.')}</p>
        <label className="grid gap-1">{text('Project folder','Folder proyek')}<input className="panel-input" value={root} onChange={e=>setRoot(e.target.value)} disabled={busy} required /></label>
        <div className="flex gap-2"><button type="button" className="panel-button" disabled={busy} onClick={()=>void discover(true)}>{text('Browse folders','Telusuri folder')}</button><button type="submit" className="panel-button panel-primary" disabled={busy}>{busy?text('Scanning…','Memindai…'):text('Scan folder','Pindai folder')}</button></div>
      </form>}
      {!scan && !compose && <button type="button" className="panel-button" disabled={busy} onClick={()=>void pickCompose()}>{text('Import Docker Compose', 'Impor Docker Compose')}</button>}
      {!scan && !compose && <details className="rounded-lg border border-line p-3">
        <summary className="cursor-pointer">{text('Clone Git repository','Klon repositori Git')}</summary>
        <form className="mt-3 space-y-3" onSubmit={e=>{e.preventDefault();void clone();}}>
          <p className="text-muted">{text('Pick an empty destination folder. Private HTTPS repositories use your configured Git credential helper. No project commands run during import.', 'Pilih folder tujuan kosong. Repositori HTTPS privat memakai kredensial Git lokal. Impor tidak menjalankan perintah proyek.')}</p>
          <label className="grid gap-1">{text('Repository HTTPS URL','URL HTTPS repositori')}<input className="panel-input" type="url" required value={repository} onChange={e=>setRepository(e.target.value)} disabled={busy}/></label>
          <label className="grid gap-1">{text('Branch','Cabang')}<input className="panel-input" required value={branch} onChange={e=>setBranch(e.target.value)} disabled={busy}/></label>
          <button type="submit" className="panel-button" disabled={busy}>{text('Choose destination and clone','Pilih tujuan dan klon')}</button>
        </form>
      </details>}
      {compose && <form className="space-y-4" onSubmit={e=>{e.preventDefault();if(!dockerReview)void reviewCompose();}}>
        <div><h3 className="font-semibold">Docker Compose</h3><p className="break-all text-muted">{compose}</p></div>
        <p className="text-muted">{text('Use local images. Import won’t build or download images or start dependencies. Docker creates missing project volumes at startup.', 'Gunakan image lokal. Impor tidak membuat atau mengunduh image maupun menjalankan dependensi. Docker membuat volume proyek yang belum ada saat mulai.')}</p>
        {services.map((service,index)=><fieldset key={service.serviceID} disabled={busy||!!saved} className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
          <legend className="px-1 font-semibold">{service.role}</legend>
          <label className="grid gap-1">{text('Compose service','Layanan Compose')}<input className="panel-input" required value={service.docker?.selectedService??''} onChange={e=>update(index,{docker:projects.DockerServiceConfig.createFrom({...service.docker,selectedService:e.target.value})})}/></label>
          <label className="grid gap-1">{text('Container port','Port kontainer')}<input className="panel-input" required type="number" min={1} max={65535} value={service.docker?.declaredContainerPort||''} onChange={e=>update(index,{docker:projects.DockerServiceConfig.createFrom({...service.docker,declaredContainerPort:e.target.valueAsNumber})})}/></label>
          <label className="grid gap-1">{text('Local port','Port lokal')}<input className="panel-input" required type="number" min={1025} max={65535} value={service.port||''} onChange={e=>update(index,{port:e.target.valueAsNumber})}/></label>
          <label className="grid gap-1">{text('Health path','Jalur pemeriksaan kesehatan')}<input className="panel-input" required value={service.health.path} onChange={e=>update(index,{health:{...service.health,path:e.target.value}})}/></label>
          <label className="grid gap-1 sm:col-span-2">{text('Folders or files the container can change (one per line)','Folder atau berkas yang dapat diubah kontainer (satu per baris)')}
            <textarea className="panel-input" rows={2} defaultValue={service.docker?.writableMountSubpaths?.join('\n')} onChange={e=>update(index,{docker:projects.DockerServiceConfig.createFrom({...service.docker,writableMountSubpaths:e.target.value.split('\n').map(path=>path.trim()).filter(Boolean)})})}/>
          </label>
          <p className="text-muted sm:col-span-2">{text('Leave blank for read-only access. Enter paths relative to the Compose folder.','Kosongkan untuk akses baca saja. Tulis jalur relatif dari folder Compose.')}</p>
          <label className="grid gap-1">{text('CPU cores','Inti CPU')}<input className="panel-input" required type="number" min={0.01} max={128} step="any" value={service.cpuCores||''} onChange={e=>update(index,{cpuCores:e.target.valueAsNumber})}/></label>
          <label className="grid gap-1">{text('RAM (MB)','RAM (MB)')}<input className="panel-input" required type="number" min={1} max={1048576} value={service.memoryMB||''} onChange={e=>update(index,{memoryMB:e.target.valueAsNumber})}/></label>
        </fieldset>)}
        {!saved && <button type="button" className="panel-button" disabled={busy} onClick={()=>{
          setDockerReview(undefined);
          setServices(services.length === 1 ? [projects.ServiceConfig.createFrom({...services[0],serviceID:'frontend',role:'frontend'}),dockerDraft(compose,'backend',services[0].port === 8081 ? 8082 : 8081)] : [projects.ServiceConfig.createFrom({...services[0],serviceID:'web',role:'web'})]);
        }}>{services.length === 1 ? text('Add backend service','Tambah layanan backend') : text('Use one service','Gunakan satu layanan')}</button>}
        {dockerReview && <section className="space-y-2 rounded-lg border border-line p-3" aria-live="polite">
          <h3 className="font-semibold">{text('Docker commands and files','Perintah dan berkas Docker')}</h3>
          {services.map(service=><div key={service.serviceID} className="space-y-1"><p>{service.role} · 127.0.0.1:{service.port} · {service.cpuCores} CPU · {service.memoryMB} MB RAM</p><p className="break-all font-mono">{dockerReview[service.serviceID].image}</p><p className="break-all font-mono">{JSON.stringify(dockerReview[service.serviceID].argv)}</p>
            {dockerReview[service.serviceID].volumes?.map(volume=><p key={volume.target} className="break-all text-muted">{text('Named volume','Volume bernama')} {volume.source} {text('to','ke')} {volume.target} ({volume.readOnly ? text('read-only','hanya baca') : text('read/write','baca/tulis')})</p>)}
            {dockerReview[service.serviceID].bindMounts?.map(mount=><p key={mount.target} className="break-all text-muted">{text('Host path','Jalur host')} {mount.source} {text('to','ke')} {mount.target} ({mount.readOnly ? text('read-only','hanya baca') : text('read/write','baca/tulis')})</p>)}
          </div>)}
          {Object.values(dockerReview).some(row=>row.bindMounts?.some(mount=>!mount.readOnly)) && <p className="text-warn">{text('This container can modify or delete files in writable host paths.','Kontainer ini dapat mengubah atau menghapus berkas di jalur host yang boleh ditulis.')}</p>}
          <p className="text-muted">{text('Stopping or removing this project keeps the data in named volumes.','Data volume bernama tetap ada saat proyek dihentikan atau dihapus.') }</p>
          <p className="text-muted">{text('Only the services you chose will start. No public tunnel will open.', 'Hanya layanan pilihan yang akan berjalan. Tidak ada tunnel publik yang dibuka.')}</p>
        </section>}
        <div className="flex flex-wrap gap-2">
          <button type="button" className="panel-button" disabled={busy||!!saved} onClick={()=>{setCompose('');setDockerReview(undefined);setServices([]);setError('');}}>{t.back}</button>
          {!dockerReview ? <button type="submit" className="panel-button panel-primary" disabled={busy}>{text('Review settings','Tinjau pengaturan')}</button> : <>
            <button type="button" className="panel-button" disabled={busy} onClick={()=>void saveCompose(false)}>{text('Save only','Simpan saja')}</button>
            <button type="button" className="panel-button panel-primary" disabled={busy} onClick={()=>void saveCompose(true)}>{text('Start locally','Jalankan lokal')}</button>
          </>}
        </div>
      </form>}
      {scan && <form className="space-y-4" onSubmit={e=>{e.preventDefault();setReview(true);}}>
        <div><h3 className="font-semibold">{scan.name}</h3><p className="break-all text-muted">{scan.rootDir}</p></div>
        {services.map((service,index)=><fieldset key={service.serviceID} disabled={busy||!!saved} className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
          <legend className="px-1 font-semibold">{service.serviceID}</legend>
          <p className="break-all text-muted sm:col-span-2">{service.rootDir}</p>
          <label className="grid gap-1">{text('Role','Peran')}<select className="panel-input" value={service.role} onChange={e=>update(index,withRole(service,e.target.value))}>{['web','frontend','backend'].map(role=><option key={role}>{role}</option>)}</select></label>
          <label className="grid gap-1">{text('Runtime','Runtime')}<select className="panel-input" value={service.runtime} disabled={!!service.recipe && service.recipe.id !== 'node-package'} onChange={e=>update(index,{runtime:e.target.value,runtimeSelection:undefined})}>{(service.recipe?.id === 'node-package' ? ['node','bun'] : ['node','bun','go','python','php','custom']).map(runtime=><option key={runtime}>{runtime}</option>)}</select></label>
          <div className="sm:col-span-2"><RuntimeSelection service={service} inventory={runtimeInventory} onChange={runtimeSelection=>update(index,{runtimeSelection})}/></div>
          <label className="grid gap-1">{text('Port','Port')}<input className="panel-input" type="number" required min={1025} max={65535} value={service.port||''} onChange={e=>update(index,{port:e.target.valueAsNumber})}/></label>
          <label className="grid gap-1">{text('CPU cores','Inti CPU')}<input className="panel-input" type="number" required min={0.01} max={128} step="any" value={service.cpuCores||''} onChange={e=>update(index,{cpuCores:e.target.valueAsNumber})}/></label>
          <label className="grid gap-1">{text('RAM (MB)','RAM (MB)')}<input className="panel-input" type="number" required min={1} max={1048576} value={service.memoryMB||''} onChange={e=>update(index,{memoryMB:e.target.valueAsNumber})}/></label>
          <label className="grid gap-1">{text('Run mode','Mode jalan')}<select className="panel-input" value={service.previewKind??''} onChange={e=>update(index,{previewKind:e.target.value})}>
            <option value="">{service.recipe ? text('Development','Pengembangan') : text('Custom command','Perintah kustom')}</option>
            {service.role!=='backend'&&(!service.recipe||service.recipe.buildScript)&&<option value="static">{text('Static hosting','Hosting statis')}</option>}
            {(!service.recipe||supportsProduction(service))&&<option value="command">{text('Production server','Server produksi')}</option>}
          </select></label>
          {service.recipe ? <p className="text-muted sm:col-span-2">{text('Recipe','Resep')}: {service.recipe.id} · {[service.recipe.devScript,service.recipe.buildScript,service.recipe.previewScript].filter(Boolean).join(' / ')} <button type="button" className="panel-button ml-2" onClick={()=>update(index,{recipe:undefined,runtime:'custom',runtimeSelection:undefined,previewKind:''})}>{text('Use custom command','Gunakan perintah kustom')}</button></p> :
            (service.previewKind === 'static' ? ['buildCommand'] as const : service.previewKind === 'command' ? ['buildCommand', 'previewCommand'] as const : ['devCommand'] as const).map(key => {
              const command = service[key];
              const label = key === 'buildCommand' ? text('Build','Build') : key === 'previewCommand' ? text('Production','Produksi') : text('Start','Mulai');
              const setCommand = (executable: string, args?: string[]) => update(index,{[key]:projects.StructuredCommand.createFrom({executable,args})});
              return <fieldset key={key} className="grid min-w-0 gap-2 sm:col-span-2">
                <legend className="font-medium">{text(`${label} command`,`Perintah ${label.toLowerCase()}`)}</legend>
                <label className="grid gap-1">{text(`${label} executable`,`Executable ${label.toLowerCase()}`)}<input className="panel-input" required value={command?.executable??''} onChange={e=>setCommand(e.target.value,command?.args)}/></label>
                <label className="grid gap-1">{text('Arguments (one per line)','Argumen (satu per baris)')}<textarea className="panel-input" rows={3} value={command?.args?.join('\n')??''} onChange={e=>setCommand(command?.executable??'',e.target.value ? e.target.value.split('\n') : undefined)}/></label>
              </fieldset>;
            })}
          {service.previewKind==='static'&&<label className="grid gap-1 sm:col-span-2">{text('Build output folder','Folder hasil build')}<input className="panel-input" required value={service.outputDir??''} onChange={e=>update(index,{outputDir:e.target.value})}/></label>}
        </fieldset>)}
        {services.length===1 && !saved && <button type="button" className="panel-button" disabled={busy} onClick={()=>void addService()}>{text('Add another service folder','Tambah folder layanan lain')}</button>}
        {backendOnly && <details className="rounded-lg border border-line p-3" onToggle={e=>{
          if(e.currentTarget.open && !connections) ListConnections().then(items=>setConnections((items??[]).filter(item=>item.provider==='vercel'))).catch(err=>setError(String(err)));
        }}>
          <summary className="cursor-pointer">{text('Link existing Vercel frontend','Hubungkan frontend Vercel yang sudah ada')}</summary>
          <fieldset disabled={busy||!!saved} className="mt-3 grid gap-2 sm:grid-cols-2" onChange={()=>setReview(false)}>
            <label className="grid gap-1">{text('Vercel connection','Koneksi Vercel')}<select className="panel-input" value={vercel.connectionID} onChange={e=>setVercel({...vercel,connectionID:e.target.value})}><option value="">{text('No connection','Tidak ada koneksi')}</option>{connections?.map(item=><option key={item.connectionID} value={item.connectionID}>{item.displayName}</option>)}</select></label>
            {linked && <><label className="grid gap-1">{text('Vercel project ID','ID proyek Vercel')}<input className="panel-input" required value={vercel.projectID} onChange={e=>setVercel({...vercel,projectID:e.target.value})}/></label><label className="grid gap-1">{text('Team ID (optional)','ID tim (opsional)')}<input className="panel-input" value={vercel.teamID} onChange={e=>setVercel({...vercel,teamID:e.target.value})}/></label><label className="grid gap-1">{text('Preview environment key','Kunci lingkungan pratinjau')}<input className="panel-input" required value={vercel.envKey} onChange={e=>setVercel({...vercel,envKey:e.target.value})}/></label></>}
          </fieldset>
        </details>}
        {review && services.some(service=>service.role==='backend') && <GatewaySettings value={backendEndpoint} disabled={busy||!!saved} onChange={value=>setBackendEndpoint(value)}/>}
        {review&&<section className="rounded-lg border border-line p-3 space-y-2"><h3 className="font-semibold">{text('Commands to run','Perintah yang akan dijalankan')}</h3><p>{services.length} {text('services','layanan')} · {totals.cpu} CPU · {totals.ram} MB RAM</p><ul className="space-y-2">{services.map(service=>{
          const choice = runtimeChoice(service,runtimeInventory,t);
          return <li key={service.serviceID} className="break-all"><p className="font-mono">{service.serviceID}: {reviewCommand(service)}{service.previewKind==='static' ? ` · ${service.outputDir}` : ''}</p><p className={choice.unavailable?'text-warn-fg':'text-muted'}>Runtime: {choice.label}{choice.unavailable?text(' — not available. Choose another runtime to start.',' — tidak tersedia. Pilih runtime lain untuk memulai.'):''}</p></li>;
        })}</ul><p className="text-muted">{text('Only this computer can access the project. Static and production modes may run a build first. Setup won’t open a public tunnel or change your provider settings.', 'Proyek hanya bisa diakses dari komputer ini. Mode statis dan produksi dapat menjalankan build terlebih dahulu. Penyiapan tidak membuka tunnel publik atau mengubah pengaturan penyedia.')}</p>{linked && <p className="text-warn-fg">{text(`To share this API later, start a Quick Tunnel and link Vercel preview project ${vercel.projectID} separately.`, `Untuk membagikan API nanti, jalankan Quick Tunnel dan hubungkan proyek pratinjau Vercel ${vercel.projectID} secara terpisah.`)}</p>}</section>}
        <div className="flex flex-wrap gap-2"><button type="button" className="panel-button" disabled={busy||!!saved} onClick={()=>{setScan(undefined);setReview(false);}}>{t.back}</button>{!review?<button type="submit" className="panel-button panel-primary" disabled={busy}>{text('Review settings','Tinjau pengaturan')}</button>:<><button type="button" className="panel-button" disabled={busy} onClick={()=>void save(false)}>{text('Save only','Simpan saja')}</button><button type="button" className="panel-button panel-primary" disabled={busy||services.some(service=>runtimeChoice(service,runtimeInventory,t).unavailable)} onClick={()=>void save(true)}>{busy?text('Working…','Memproses…'):requiresBuild?text('Build and start locally','Build dan jalankan lokal'):text('Start locally','Jalankan lokal')}</button></>}</div>
      </form>}
      {error&&<p role="alert" className="break-words text-bad-fg">{error}</p>}
    </div>
  </dialog>;
}
