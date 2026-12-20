import { useEffect, useRef, useState } from 'react';
import { X } from 'lucide-react';
import { PickDirectory, ScanApplication, SaveApplication, StartApplication } from '../../wailsjs/go/main/App';
import { OnFileDrop, OnFileDropOff } from '../../wailsjs/runtime/runtime';
import { projects, type scanner } from '../../wailsjs/go/models';
import { useDialogFocus } from '../lib/useDialogFocus';
import { useLang } from '../i18n';

interface Props {
  open: boolean;
  onComplete: () => void;
  onClose: () => void;
  onViewProject?: (id: string) => void;
}

export function AddProjectModal({open, ...props}: Props) {
  return open ? <ImportDialog {...props} /> : null;
}

function ImportDialog({onComplete, onClose, onViewProject}: Omit<Props, 'open'>) {
  const {lang, t} = useLang();
  const text = (en: string, id: string) => lang === 'id' ? id : en;
  const dialog = useRef<HTMLDialogElement>(null);
  const [root, setRoot] = useState('');
  const [scan, setScan] = useState<scanner.ApplicationScanResult>();
  const [services, setServices] = useState<projects.ServiceConfig[]>([]);
  const [busy, setBusy] = useState(false);
  const [review, setReview] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState('');
  useDialogFocus(dialog, () => { if (!busy) onClose(); });
  useEffect(() => { dialog.current?.showModal(); }, []);

  const discover = async (browse: boolean, dropped?: string) => {
    setBusy(true);
    setError('');
    try {
      const folder = dropped || (browse ? await PickDirectory() : root.trim());
      if (!folder) return;
      const result = await ScanApplication(folder);
      setRoot(folder);
      setScan(result);
      setReview(false);
      setServices(result.services.map(candidate => projects.ServiceConfig.createFrom({
        ...candidate, runtimeKind:'native', bindAddress:'127.0.0.1', memoryMB:512, cpuCores:1,
        health:{path:'/',expectedStatus:200,startupSeconds:45},
      })));
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  useEffect(() => {
    if (scan || busy) return;
    OnFileDrop((_x, _y, paths) => { if (paths[0]) void discover(false, paths[0]); }, true);
    return () => OnFileDropOff();
  }, [scan, busy]);
  const save = async (launch: boolean) => {
    if (!scan || !services.length || busy) return;
    setBusy(true);
    setError('');
    try {
      const id = saved || await SaveApplication(scan.rootDir, projects.ProjectConfig.createFrom({
        services, publishing:{mode:'off',target:services.some(s=>s.role==='backend') && !services.some(s=>s.role==='frontend') ? 'api' : 'site'},
      }));
      setSaved(id);
      onComplete();
      if (launch) await StartApplication(id);
      onComplete();
      onViewProject?.(id);
      onClose();
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  const update = (index: number, patch: Partial<projects.ServiceConfig>) => {
    setReview(false);
    setServices(old => old.map((s,i) => i===index ? projects.ServiceConfig.createFrom({...s,...patch}) : s));
  };
  const totals = services.reduce((sum,s)=>({cpu:sum.cpu+s.cpuCores,ram:sum.ram+s.memoryMB}),{cpu:0,ram:0});
  const canStart = services.some(s => s.previewKind !== 'static');
  return <dialog ref={dialog} aria-label={t.addProject} className="fixed inset-0 m-auto max-h-[92vh] w-[calc(100%-2rem)] max-w-3xl overflow-y-auto rounded-xl border border-line bg-surface p-0 text-sm text-fg backdrop:bg-black/45" onCancel={e=>{e.preventDefault();if(!busy)onClose();}}>
    <header className="sticky top-0 z-10 flex items-center justify-between border-b border-line bg-surface p-4">
      <h2 className="text-lg font-semibold">{t.addProject}</h2><button type="button" className="panel-icon" aria-label={t.close} disabled={busy} onClick={onClose}><X size={18}/></button>
    </header>
    <div className="space-y-4 p-4 sm:p-6">
      {!scan && <form className="space-y-3" style={{'--wails-drop-target':'drop'} as React.CSSProperties} onSubmit={e=>{e.preventDefault();void discover(false);}}>
        <p className="text-muted">{text('Choose a workspace containing a web application, API, or frontend/backend pair. Scanning does not run project commands.', 'Pilih ruang kerja aplikasi web, API, atau pasangan frontend/backend. Pemindaian tidak menjalankan perintah proyek.')}</p>
        <label className="grid gap-1">{text('Workspace folder','Folder ruang kerja')}<input className="panel-input" value={root} onChange={e=>setRoot(e.target.value)} disabled={busy} required /></label>
        <div className="flex gap-2"><button type="button" className="panel-button" disabled={busy} onClick={()=>void discover(true)}>{text('Browse folders','Telusuri folder')}</button><button className="panel-button panel-primary" disabled={busy}>{busy?text('Scanning…','Memindai…'):text('Scan workspace','Pindai ruang kerja')}</button></div>
      </form>}
      {scan && <form className="space-y-4" onSubmit={e=>{e.preventDefault();setReview(true);}}>
        <div><h3 className="font-semibold">{scan.name}</h3><p className="break-all text-muted">{scan.rootDir}</p></div>
        {services.map((service,index)=><fieldset key={service.serviceID} disabled={busy||!!saved} className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
          <legend className="px-1 font-semibold">{service.serviceID}</legend>
          <p className="break-all text-muted sm:col-span-2">{service.rootDir}</p>
          <label className="grid gap-1">{text('Role','Peran')}<select className="panel-input" value={service.role} onChange={e=>update(index,{role:e.target.value})}>{['web','frontend','backend'].map(role=><option key={role}>{role}</option>)}</select></label>
          <label className="grid gap-1">Runtime<select className="panel-input" value={service.runtime} disabled={!!service.recipe} onChange={e=>update(index,{runtime:e.target.value})}>{['node','bun','go','python','php','custom'].map(runtime=><option key={runtime}>{runtime}</option>)}</select></label>
          <label className="grid gap-1">Port<input className="panel-input" type="number" required min={1025} max={65535} value={service.port||''} onChange={e=>update(index,{port:e.target.valueAsNumber})}/></label>
          <label className="grid gap-1">CPU cores<input className="panel-input" type="number" required min={0.01} max={128} step="any" value={service.cpuCores||''} onChange={e=>update(index,{cpuCores:e.target.valueAsNumber})}/></label>
          <label className="grid gap-1">RAM (MB)<input className="panel-input" type="number" required min={1} max={1048576} value={service.memoryMB||''} onChange={e=>update(index,{memoryMB:e.target.valueAsNumber})}/></label>
          <label className="grid gap-1">{text('Deployment','Deployment')}<select className="panel-input" value={service.previewKind??''} onChange={e=>update(index,{previewKind:e.target.value})}><option value="">Development</option>{service.outputDir&&<option value="static">Static hosting</option>}{(service.previewCommand||service.recipe?.previewScript)&&<option value="command">Production server</option>}</select></label>
          {service.recipe ? <p className="text-muted sm:col-span-2">Recipe: {service.recipe.id} · {[service.recipe.devScript,service.recipe.buildScript,service.recipe.previewScript].filter(Boolean).join(' / ')} <button type="button" className="panel-button ml-2" onClick={()=>update(index,{recipe:undefined,runtime:'custom',devCommand:projects.StructuredCommand.createFrom({executable:'',args:[]})})}>{text('Use custom command','Gunakan perintah kustom')}</button></p> : <div className="grid gap-2 sm:col-span-2"><label className="grid gap-1">{text('Start executable','Executable mulai')}<input className="panel-input" required value={service.devCommand?.executable??''} onChange={e=>update(index,{devCommand:projects.StructuredCommand.createFrom({executable:e.target.value,args:service.devCommand?.args??[]})})}/></label><label className="grid gap-1">{text('Arguments (one per line)','Argumen (satu per baris)')}<textarea className="panel-input" rows={3} value={service.devCommand?.args?.join('\n')??''} onChange={e=>update(index,{devCommand:projects.StructuredCommand.createFrom({executable:service.devCommand?.executable??'',args:e.target.value ? e.target.value.split('\n') : []})})}/></label></div>}
          {service.previewKind==='static'&&<label className="grid gap-1 sm:col-span-2">{text('Build output folder','Folder hasil build')}<input className="panel-input" required value={service.outputDir??''} onChange={e=>update(index,{outputDir:e.target.value})}/></label>}
        </fieldset>)}
        {review&&<section className="rounded-lg border border-line p-3 space-y-2"><h3 className="font-semibold">{text('Review execution','Tinjau eksekusi')}</h3><p>{services.length} services · {totals.cpu} CPU · {totals.ram} MB RAM</p><p className="text-muted">{text('Private loopback only. No public tunnel or provider changes. Development commands run only if you approve launch. Build static or production artifacts from Project Detail after saving.', 'Hanya loopback privat. Tidak ada tunnel publik atau perubahan provider. Perintah pengembangan dijalankan hanya dengan persetujuan. Build artefak statis atau produksi dari Detail Proyek setelah menyimpan.')}</p></section>}
        <div className="flex flex-wrap gap-2"><button type="button" className="panel-button" disabled={busy||!!saved} onClick={()=>{setScan(undefined);setReview(false);}}>{t.back}</button>{!review?<button className="panel-button panel-primary" disabled={busy}>{text('Review configuration','Tinjau konfigurasi')}</button>:<><button type="button" className="panel-button" disabled={busy} onClick={()=>void save(false)}>{text('Save only','Simpan saja')}</button><button type="button" className="panel-button panel-primary" disabled={busy||!canStart||services.some(s=>s.previewKind==='command')} onClick={()=>void save(true)}>{busy?text('Working…','Memproses…'):text('Approve private launch','Setujui mulai privat')}</button></>}</div>
      </form>}
      {error&&<p role="alert" className="break-words text-bad-fg">{error}</p>}
    </div>
  </dialog>;
}
