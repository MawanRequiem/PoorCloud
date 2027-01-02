import { useUnsavedNavigation } from "../lib/useUnsavedNavigation";
import {draftEnvironmentImpact, formatEnvironment, parseEnvironment, reviewEnvironment as buildEnvironmentReview, validateEnvironmentEdits} from "../lib/environment";
import {EnvironmentReview} from "../components/EnvironmentReview";
import {EnvironmentFileUpdate} from "../components/EnvironmentFileUpdate";
import React, { useEffect, useRef, useState } from "react";
import {
  ArrowLeft,
  Copy,
  Check,
  ExternalLink,
  Play,
  Square,
  Globe,
  QrCode,
  Sliders,
  Terminal,
  Activity,
  Monitor,
  Trash2,
  AlertTriangle,
  LoaderCircle,
} from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { ResourceChart } from "../components/ResourceChart";
import { ServiceHistory } from "../components/ServiceHistory";
import { StatusDot } from "../components/StatusDot";
import { FrontendConnection } from "../components/FrontendConnection";
import { PublicationControls } from "../components/PublicationControls";
import { GatewaySettings } from "../components/GatewaySettings";
import { RuntimeSelection, runtimeChoice, useRuntimeInventory } from "../components/RuntimeSelection";
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import {
  UpdateProjectSettings,
  RemoveProject,
  RemoveProjectPublishingResources,
  ScanProject,
  ListConnections,
  BuildService,
  CancelOperation,
  GetOperation,
  StartService,
  StartPreview,
  StopService,
  ApplyLiveLimits,
  PrepareLiveLimits,
  RestartWithLimits,
  RunURLActions,
  ReconcileURLAction,
  PrepareGitDeployment,
  ApplyGitDeployment,
  GetServiceHistoryWindows,
  ListProjectActivity,
  GetSystemInfo,
  LoadConfig,
  PickEnvironmentImport,
  ReviewProjectDocker,
  SaveProjectDockerReview,
} from "../../wailsjs/go/main/App";
import { useLang } from "../i18n";
import type { ProjectState } from "../types";
import { projects, core } from "../../wailsjs/go/models";

interface ProjectDetailProps {
  project: ProjectState;
  sidebarOpen: boolean;
  onBack: () => void;
  onShowLogs?: () => void;
  onStart: (projectID: string) => void;
  onStop: (projectID: string) => void;
  onUpdated?: () => void;
}

type DetailTab = "overview" | "settings";

const activeBuilds = new Map<string, {serviceID:string;id?:string;phase?:string;previewKind?:string;pending?:Promise<{id:string;phase?:string}>}>();
function endpointKeysForService(endpoint: projects.BackendEndpointConfig, serviceRole: string) {
if (serviceRole !== 'frontend') return [];
const keys = (endpoint.bindings ?? []).map(binding => binding.envKey);
if (endpoint.endpointEnvKey) keys.push(endpoint.endpointEnvKey);
if (!(endpoint.bindings ?? []).length) keys.push('VITE_API_URL');
return keys;
}

function savedEnvironmentKeys(service: projects.ServiceConfig, config?: projects.ProjectConfig) {
const protectedKeys = new Set(['PORT', 'HOST']);
for (const key of Object.keys(service.secretRefs ?? {})) protectedKeys.add(key.toUpperCase());
for (const item of config?.services ?? []) for (const key of Object.keys(item.secretRefs ?? {})) protectedKeys.add(key.toUpperCase());
for (const key of Object.keys(config?.environment ?? {})) protectedKeys.add(key.toUpperCase());
for (const binding of config?.frontend?.bindings ?? []) protectedKeys.add(binding.envKey.toUpperCase());
if (config?.frontend?.envKey) protectedKeys.add(config.frontend.envKey.toUpperCase());
for (const binding of config?.backendEndpoint?.bindings ?? []) protectedKeys.add(binding.envKey.toUpperCase());
if (config?.backendEndpoint?.endpointEnvKey) protectedKeys.add(config.backendEndpoint.endpointEnvKey.toUpperCase());
for (const action of config?.urlActions ?? []) if (action.key) protectedKeys.add(action.key.toUpperCase());
const hasCustomBackendEndpoint = Boolean(config?.backendEndpoint?.endpointEnvKey || config?.backendEndpoint?.bindings?.length);
return Object.keys(service.envBindings ?? {}).filter(key => {
const upperKey = key.toUpperCase();
return !protectedKeys.has(upperKey) &&
!['CLOUDFLARE_', 'CF_API_', 'VERCEL_', 'GITHUB_TOKEN'].some(prefix => upperKey.startsWith(prefix)) &&
(upperKey !== 'VITE_API_URL' || hasCustomBackendEndpoint);
});
}

function endpointImpact(service: projects.ServiceConfig, endpoint: projects.BackendEndpointConfig, savedEndpoint: projects.BackendEndpointConfig) {
if (service.role !== 'frontend') return {changed:false,browserBuild:false};
const browserBindings = (endpoint.bindings ?? []).filter(binding => binding.consumer === 'browser').map(binding => binding.envKey);
const savedBrowserBindings = (savedEndpoint.bindings ?? []).filter(binding => binding.consumer === 'browser').map(binding => binding.envKey);
const serverBindings = (endpoint.bindings ?? []).filter(binding => binding.consumer === 'server').map(binding => binding.envKey);
const savedServerBindings = (savedEndpoint.bindings ?? []).filter(binding => binding.consumer === 'server').map(binding => binding.envKey);
if (!(endpoint.bindings ?? []).length) browserBindings.push('VITE_API_URL');
if (!(savedEndpoint.bindings ?? []).length) savedBrowserBindings.push('VITE_API_URL');
const bindingChanged = (current: string[], saved: string[]) => current.length !== saved.length || current.some((key,index)=>key !== saved[index]);
const routeChanged = endpoint.mode !== savedEndpoint.mode || endpoint.gatewayMode !== savedEndpoint.gatewayMode || endpoint.apiPrefix !== savedEndpoint.apiPrefix || endpoint.endpointURL !== savedEndpoint.endpointURL || endpoint.endpointEnvKey !== savedEndpoint.endpointEnvKey;
const browserChanged = bindingChanged(browserBindings, savedBrowserBindings);
const serverChanged = bindingChanged(serverBindings, savedServerBindings);
const relevant = browserBindings.length > 0 || savedBrowserBindings.length > 0 || serverBindings.length > 0 || savedServerBindings.length > 0 || Boolean(endpoint.endpointEnvKey || savedEndpoint.endpointEnvKey);
const changed = relevant && (routeChanged || browserChanged || serverChanged);
return {changed,browserBuild:relevant && (browserChanged || (routeChanged && (browserBindings.length > 0 || savedBrowserBindings.length > 0)))};
}

function ProjectActivity({projectID}: {projectID:string}) {
  const { lang } = useLang();
  const text = (en: string, id: string) => lang === "id" ? id : en;
  const [journal,setJournal] = useState<'events'|'deployments'>();
  const [items,setItems] = useState<core.Activity[]>();
  const [error,setError] = useState('');
  useEffect(()=>{
    if (!journal) return;
    let active=true;
    ListProjectActivity(projectID,journal).then(value=>{if(active)setItems(value??[]);}).catch(reason=>{if(active)setError(String(reason));});
    return ()=>{active=false;};
  },[projectID,journal]);
  return <section className="rounded-xl border border-line bg-surface p-4 space-y-2">
    <h3 className="font-semibold">{text("Project activity", "Aktivitas proyek")}</h3>
    <div className="flex flex-wrap gap-2">{(['events','deployments'] as const).map(kind=><button type="button" key={kind} className="panel-button" aria-pressed={journal===kind} onClick={()=>{
      if (journal === kind) {
        return;
      }
      setItems(undefined);
      setError('');
      setJournal(kind);
    }}>{kind==='events'?text('Events','Aktivitas'):text('Deployment history','Riwayat penerapan')}</button>)}</div>
    {error && <p role="alert" className="text-warn-fg">{error}</p>}
    {!error && journal && !items && <output className="block" aria-live="polite">{text('Loading activity…','Memuat aktivitas…')}</output>}
    {!error && journal && items && items.length === 0 && <p className="text-muted">{text('No activity recorded.','Belum ada aktivitas.')}</p>}
    {!error && journal && items && items.length > 0 && <ul className="max-h-64 overflow-auto divide-y divide-line">{items.map((item,index)=><li key={`${item.timestamp}:${index}`} className="py-1"><time dateTime={new Date(item.timestamp).toISOString()} className="text-muted">{new Date(item.timestamp).toLocaleString()}</time> · {item.serviceID && `${item.serviceID} · `}{item.kind} · {item.status}</li>)}</ul>}
  </section>;
}

export const ProjectDetail: React.FC<ProjectDetailProps> = ({
  project,
  sidebarOpen,
  onBack,
  onShowLogs,
  onStart,
  onStop,
  onUpdated,
}) => {
  const { lang, t } = useLang();
  const text = (en: string, id: string) => lang === "id" ? id : en;
  const [activeTab, setActiveTab] = useState<DetailTab>("overview");
  const runtimeInventory = useRuntimeInventory(activeTab === 'settings' && !!project.config?.services?.length);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const [showQR, setShowQR] = useState(false);
  const [showFrontendModal, setShowFrontendModal] = useState(false);
  const [previewAction, setPreviewAction] = useState<string | null>(null);
  const [buildOperation, setBuildOperation] = useState<{serviceID:string;id:string;phase?:string}>();
  const mounted = useRef(true);
  const operationPollTimer = useRef<number | undefined>(undefined);
  const operationPollResolve = useRef<(() => void) | undefined>(undefined);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; clearTimeout(operationPollTimer.current); operationPollTimer.current = undefined; operationPollResolve.current?.(); operationPollResolve.current = undefined; }; }, []);

  const isRunning = project.processStatus === "running" || project.status === "running";
  const isPartial = project.processStatus === "partial";
  const [serviceAction, setServiceAction] = useState<string | null>(null);
  const [serviceError, setServiceError] = useState("");
  const [limitDraft, setLimitDraft] = useState<projects.LiveLimitRequest>();
  const [limitImpact, setLimitImpact] = useState<projects.LiveLimitImpact>();
  const [limitBusy, setLimitBusy] = useState(false);
  const [serviceHistory, setServiceHistory] = useState<{serviceID:string;history?:core.ServiceHistory;error?:string}>();
  const historyRequest = useRef(0);
  const loadServiceHistory = async (serviceID: string) => {
    const request = ++historyRequest.current;
    setServiceHistory({serviceID});
    try {
      const history = await GetServiceHistoryWindows(project.projectID, serviceID);
      if (request === historyRequest.current) setServiceHistory({serviceID, history});
    } catch (err) {
      if (request === historyRequest.current) setServiceHistory({serviceID,error:String(err)});
    }
  };
  useEffect(() => {
    setServiceHistory(undefined);
    return () => { historyRequest.current++; };
  }, [project.projectID]);

  const applyLimits = async (restart: boolean) => {
    if (!limitDraft || !limitImpact || limitBusy) return;
    setLimitBusy(true);
    setServiceError("");
    try {
      if (restart) await RestartWithLimits(limitDraft);
      else await ApplyLiveLimits({ ...limitDraft, cpuCores: limitImpact.cpu === "live" ? limitDraft.cpuCores : limitImpact.currentCPUCores, memoryMB: limitImpact.memory === "live" ? limitDraft.memoryMB : limitImpact.currentMemoryMB });
      setLimitDraft(undefined);
      setLimitImpact(undefined);
    } catch (err) {
      setServiceError(String(err));
    } finally {
      setLimitBusy(false);
      onUpdated?.();
    }
  };
  const isStarting = project.processStatus === "starting" || project.status === "launching";
  const isStopping = project.processStatus === "stopping";

  useEffect(() => {
    let active = true;
    const saved = activeBuilds.get(project.projectID);
    if (!saved) return;
    setPreviewAction(saved.serviceID);
    const restore = async () => {
      try {
        const started = saved.pending ? await saved.pending : saved;
        if (!active) return;
        const current = activeBuilds.get(project.projectID);
        if (current !== saved || !started.id) return;
        const operation = await GetOperation(started.id);
        if (!active || activeBuilds.get(project.projectID) !== saved) return;
        if (started.id !== saved.id || operation.id !== started.id || operation.kind !== "service-build" || operation.projectID !== project.projectID || operation.serviceID !== saved.serviceID) {
          if (activeBuilds.get(project.projectID) === saved) activeBuilds.delete(project.projectID);
          setPreviewAction(null);
          return;
        }
        if (operation.status !== "running") {
          if (activeBuilds.get(project.projectID) === saved) activeBuilds.delete(project.projectID);
          setPreviewAction(null);
          return;
        }
        const known = {...saved,id:started.id,phase:operation.phase};
        setBuildOperation(known);
        const finished = await waitForOperation(started.id);
        if (finished.status === "failed") setServiceError(saved.previewKind === "static"
          ? `Static build failed; the previous preview remains active. ${finished.message}`
          : `Command build failed; the service remains stopped and logs are retained. ${finished.message}`);
        if (active) { if (activeBuilds.get(project.projectID) === saved) activeBuilds.delete(project.projectID); setBuildOperation(undefined); setPreviewAction(null); }
      } catch {
        if (active) { if (activeBuilds.get(project.projectID) === saved) activeBuilds.delete(project.projectID); setBuildOperation(undefined); setPreviewAction(null); }
      }
    };
    void restore();
    return () => { active = false; };
  }, [project.projectID]);

  const waitForOperation = async (operationID: string) => {
    for (;;) {
      const operation = await GetOperation(operationID);
      if (!mounted.current || operation.status !== "running") return operation;
      setBuildOperation(current => current?.id === operationID ? {...current,phase:operation.phase} : current);
      const {promise, resolve} = Promise.withResolvers<void>();
      operationPollResolve.current = resolve;
      operationPollTimer.current = window.setTimeout(() => {
        operationPollTimer.current = undefined;
        operationPollResolve.current = undefined;
        resolve();
      }, 100);
      await promise;
      if (!mounted.current) return operation;
    }
  };

  const tunnelStatus = project.tunnelStatus || "DISCONNECTED";
  const tunnelLabel =
    tunnelStatus === "CONNECTED"
      ? t.tunnelConnected
      : tunnelStatus === "CONNECTING"
        ? t.tunnelConnecting
        : tunnelStatus === "FAILED"
          ? t.tunnelFailed
          : t.tunnelDisconnected;

  const handleCopy = async () => {
    if (!project.tunnelURL) return;
    try {
      await navigator.clipboard.writeText(project.tunnelURL);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setCopyError(String(err));
    }
  };

  const services = project.config?.services;
  const memoryLimitMB = services?.length ? services.reduce((total, service) => total + service.memoryMB, 0) : project.memoryLimitMB;
  const cpuCores = services?.length ? services.reduce((total, service) => total + service.cpuCores, 0) : project.cpuCores;
  const cpuLimitPct = (cpuCores ?? 0) * 100;

  // --- Project Settings State ---
  const [cfConnections, setCfConnections] = useState<core.ProviderConnection[]>([]);
  const hasServicePair = (project.config?.services?.length ?? 0) > 1;
  const settingsLocked = isRunning || isStarting || isStopping || project.processStatus === "partial" || (project.processStatus === "failed" && (project.services?.some(service => !!service.runID) ?? false));
  const [draftPort, setDraftPort] = useState(project.port || 3000);
  const [serviceSettings, setServiceSettings] = useState<Record<string, {port:number; memoryMB:number; cpuCores:number; health:projects.HealthConfig; commandMode:'recipe'|'custom'; commandEdited:boolean; executable:string; args:string; recipeScript:string}>>({});
  const [draftScript, setDraftScript] = useState(project.scriptName || "dev");
  const [draftRuntime, setDraftRuntime] = useState(project.runtime || "node");
  const [draftMem, setDraftMem] = useState(project.memoryLimitMB || 1024);
  const [draftCPU, setDraftCPU] = useState(project.cpuCores || 2);
  const [availableScripts, setAvailableScripts] = useState<string[]>([project.scriptName || "dev"]);

  // Publishing draft settings
  const [draftPubMode, setDraftPubMode] = useState<string>(
    project.config?.publishing?.mode || "off"
  );
  const [draftPubConn, setDraftPubConn] = useState<string>(
    project.config?.publishing?.connectionID || ""
  );
  const [draftPubHostname, setDraftPubHostname] = useState<string>(
    project.config?.publishing?.hostname || ""
  );

  // Health draft settings
  const [draftHealthPath, setDraftHealthPath] = useState<string>(
    project.config?.health?.path || "/"
  );
  const [draftHealthStatus, setDraftHealthStatus] = useState<number>(
    project.config?.health?.expectedStatus || 200
  );
  const [draftHealthStartup, setDraftHealthStartup] = useState<number>(
    project.config?.health?.startupSeconds || 45
  );

  const [draftActions, setDraftActions] = useState<projects.URLAction[]>(project.config?.urlActions ?? []);
  const [environmentDraft, setEnvironmentDraft] = useState(() => formatEnvironment(project.config?.environment));
  const [serviceEnvironments, setServiceEnvironments] = useState<Record<string,{inherit:boolean;values:string}>>({});
  const [deploymentModes, setDeploymentModes] = useState<Record<string,string>>({});
  const [runtimeSelections, setRuntimeSelections] = useState<Record<string,projects.RuntimeSelectionConfig>>({});
  const [writableHosts, setWritableHosts] = useState<Record<string,string>>({});
  const [endpointDraft, setEndpointDraft] = useState(() => projects.BackendEndpointConfig.createFrom(project.config?.backendEndpoint ?? {mode:'local',gatewayMode:'direct',apiPrefix:'/api'}));
  const singleService = project.config?.services?.length === 1 ? project.config.services[0] : undefined;
  const legacyRuntimeEditable = !hasServicePair && (!singleService || ['node','bun'].includes(singleService.runtime)) && singleService?.runtimeKind !== 'docker';
  const [environmentReview, setEnvironmentReview] = useState<{serviceID:string; sources:{source:string;values?:Record<string,string>;keys?:string[]}[]; context:{windows:boolean;originalInherit:boolean;draftInherit:boolean;originalGlobal:Record<string,string>;draftGlobal:Record<string,string>;originalProject:Record<string,string>;draftProject:Record<string,string>;originalService:Record<string,string>;draftService:Record<string,string>;secretKeys:string[];endpointKeys:string[];endpointChanged:boolean;browserBuild:boolean}}>();
  const [environmentImpact, setEnvironmentImpact] = useState<{serviceID:string; changed:boolean; browserBuild:boolean}>();
  const [environmentReviewError, setEnvironmentReviewError] = useState('');
  const environmentReviewRequest = useRef(0);
  const invalidateEnvironmentReview = () => {
    environmentReviewRequest.current++;
    setEnvironmentReview(undefined);
    setEnvironmentImpact(undefined);
    setEnvironmentReviewError('');
  };
  async function reviewEnvironment(service: projects.ServiceConfig) {
    const request = ++environmentReviewRequest.current;
    setEnvironmentReview(undefined);
    setEnvironmentImpact(undefined);
    setEnvironmentReviewError('');
    try {
    const draft = serviceEnvironments[service.serviceID];
    const inherits = draft?.inherit ?? Boolean(service.inheritEnvironment);
    const [host, config] = await Promise.all([GetSystemInfo(), LoadConfig()]);
      const sources: {source:string;values?:Record<string,string>;keys?:string[]}[] = [];
      if (config && inherits) sources.push({source:'Global',values:config.environment??{}},{source:'Project',values:parseEnvironment(environmentDraft)});
      sources.push({source:'Service',values:draft ? parseEnvironment(draft.values) : service.envBindings??{}},{source:'Credential',keys:Object.keys(service.secretRefs??{})});
      const endpoint = endpointDraft;
      const endpointKeys = endpointKeysForService(endpoint, service.role);
      const reservedEndpointKeys = endpointKeys;
      if (endpointKeys.length) sources.push({source:'Endpoint',values:Object.fromEntries(endpointKeys.map(key=>[key,endpoint.endpointURL ?? project.backendEndpointURL ?? project.tunnelURL ?? '']))});
      const normalized = host.os==='windows' ? sources.map(source=>({...source,values:source.values && Object.fromEntries(Object.entries(source.values).map(([key,value])=>[key.toUpperCase(),value])),keys:source.keys?.map(key=>key.toUpperCase())})) : sources;
      const savedEndpoint = projects.BackendEndpointConfig.createFrom(project.config?.backendEndpoint ?? {mode:'local',gatewayMode:'direct',apiPrefix:'/api'});
      const endpointChange = endpointImpact(service, endpoint, savedEndpoint);
      const serviceValues = draft ? parseEnvironment(draft.values) : service.envBindings??{};
      const secretKeys = Object.keys(service.secretRefs??{});
      const context = {windows:host.os==='windows',originalInherit:Boolean(service.inheritEnvironment),draftInherit:Boolean(inherits),originalGlobal:config?.environment??{},draftGlobal:config?.environment??{},originalProject:project.config?.environment??{},draftProject:parseEnvironment(environmentDraft),originalService:service.envBindings??{},draftService:serviceValues,secretKeys,endpointKeys:reservedEndpointKeys,endpointChanged:endpointChange.changed,browserBuild:endpointChange.browserBuild};
      const impact = draftEnvironmentImpact(context);
      if (request === environmentReviewRequest.current) {
        setEnvironmentReview({serviceID:service.serviceID,sources:normalized,context});
        setEnvironmentImpact({serviceID:service.serviceID,changed:impact.changed||endpointChange.changed,browserBuild:endpointChange.browserBuild});
      }
    } catch (err) { if (request === environmentReviewRequest.current) setEnvironmentReviewError(String(err)); }
  }
  const [actionResults, setActionResults] = useState<projects.URLActionResult[]>([]);
  const [actionsBusy, setActionsBusy] = useState(false);
  const [actionError, setActionError] = useState("");
  const [gitServices, setGitServices] = useState<string[]>(() => project.config?.services?.slice(0,1).map(service=>service.serviceID) ?? []);
  const [gitBranch,setGitBranch] = useState("main");
  const [gitRemote,setGitRemote] = useState("origin");
  const [gitReview,setGitReview] = useState<projects.GitUpdate>();
  const [gitBusy,setGitBusy] = useState(false);
  const [gitMessage,setGitMessage] = useState("");
  const reviewGit = async () => {
    setGitBusy(true);setGitMessage("");setGitReview(undefined);
    try { setGitReview(await PrepareGitDeployment(project.projectID,gitServices,gitBranch,gitRemote,project.configRevision)); }
    catch(err){setGitMessage(String(err));}
    finally{setGitBusy(false);}
  };
  const deployGit = async () => {
    if(!gitReview)return;
    setGitBusy(true);setGitMessage("");
    try { await ApplyGitDeployment(gitReview.reviewID);setGitMessage("Deployment completed"); }
    catch(err){setGitMessage(String(err));}
    finally{setGitBusy(false);setGitReview(undefined);onUpdated?.();}
  };
  const reconcileURLAction = async (result:projects.URLActionResult, delivered:boolean) => {
    setActionsBusy(true);
    setActionError('');
    try {
      await ReconcileURLAction(project.projectID,result.id,result.configRevision,result.endpointGeneration,delivered);
      setActionResults(old=>old.map(item=>item.id===result.id?{...item,status:delivered?'succeeded':'failed',message:delivered?text('Confirmed.','Dikonfirmasi.'):text('Run pending actions to retry.','Jalankan tindakan tertunda untuk mencoba lagi.')}:item));
    } catch (err) { setActionError(String(err)); }
    finally { setActionsBusy(false); }
  };
  const runURLActions = async () => {
    setActionsBusy(true);
    setActionError("");
    try { setActionResults(await RunURLActions(project.projectID, project.configRevision) ?? []); }
    catch (err) { setActionError(String(err)); }
    finally { setActionsBusy(false); }
  };
  const [settingsSaving, setSettingsSaving] = useState(false);
  const [settingsSuccess, setSettingsSuccess] = useState(false);
  const [settingsError, setSettingsError] = useState<string | null>(null);
  const [dockerReview, setDockerReview] = useState<{projectID:string; revision:number; rows:projects.DockerReview[]}>();
  const currentDockerReview = dockerReview?.projectID === project.projectID && dockerReview.revision === project.configRevision ? dockerReview : undefined;
  const [cleanupSaving, setCleanupSaving] = useState(false);
  const [cleanupError, setCleanupError] = useState<string | null>(null);

  // Load available Cloudflare connections
  useEffect(() => {
    ListConnections()
      .then((conns) => {
        setSettingsError(null);
        const cfs = (conns || []).filter((c) => c.provider === "cloudflare");
        setCfConnections(cfs);
        if (cfs.length > 0 && !draftPubConn) {
          setDraftPubConn(cfs[0].connectionID);
        }
      })
      .catch((err) => setSettingsError(String(err)));
  }, []);

  // Rescan scripts on mount / folder change
  useEffect(() => {
    if (project.projectPath) {
      ScanProject(project.projectPath)
        .then((res) => {
          if (res?.scripts) {
            const keys = Object.keys(res.scripts);
            if (keys.length > 0) setAvailableScripts(keys);
          }
        })
        .catch((err) => setSettingsError(String(err)));
    }
  }, [project.projectPath]);

  const draftRevision = useRef(project.configRevision);
  const savedPending = useRef(false);
  const previousProject = useRef(project.projectID);
  const draftDirty = useRef(false);

  const resetSettingsDraft = () => {
    draftRevision.current = project.configRevision;
    invalidateEnvironmentReview();
    setDraftPort(project.port || 3000);
    setDraftScript(project.scriptName || "dev");
    setDraftRuntime(project.runtime || "node");
    setDraftMem(project.memoryLimitMB || 1024);
    setDraftCPU(project.cpuCores || 2);
    setDraftPubMode(project.config?.publishing?.mode || "off");
    setDraftPubConn(project.config?.publishing?.connectionID || "");
    setDraftPubHostname(project.config?.publishing?.hostname || "");
    setDraftHealthPath(project.config?.health?.path || "/");
    setDraftHealthStatus(project.config?.health?.expectedStatus || 200);
    setDraftHealthStartup(project.config?.health?.startupSeconds || 45);
    setDraftActions(project.config?.urlActions ?? []);
    setEnvironmentDraft(formatEnvironment(project.config?.environment));
    setServiceEnvironments({});
    setDeploymentModes({});
    setRuntimeSelections({});
    setWritableHosts({});
    setEndpointDraft(projects.BackendEndpointConfig.createFrom(project.config?.backendEndpoint ?? {mode:'local',gatewayMode:'direct',apiPrefix:'/api'}));
    setServiceSettings({});
  };

  // Sync draft ONLY when project ID or revision changes (telemetry updates won't erase edits!)
  useEffect(() => {
    if (previousProject.current === project.projectID && draftDirty.current && !savedPending.current) return;
    previousProject.current = project.projectID;
    savedPending.current = false;
    resetSettingsDraft();
  }, [project.projectID, project.configRevision]);

  const isSettingsDirty =
    draftPort !== (project.port || 3000) ||
    draftScript !== (project.scriptName || "dev") ||
    draftRuntime !== (project.runtime || "node") ||
    draftMem !== (project.memoryLimitMB || 1024) ||
    draftCPU !== (project.cpuCores || 2) ||
    draftPubMode !== (project.config?.publishing?.mode || "off") ||
    (draftPubMode === "named" && draftPubConn !== (project.config?.publishing?.connectionID || "")) ||
    (draftPubMode === "named" && draftPubHostname !== (project.config?.publishing?.hostname || "")) ||
    draftHealthPath !== (project.config?.health?.path || "/") ||
    draftHealthStatus !== (project.config?.health?.expectedStatus || 200) ||
    draftHealthStartup !== (project.config?.health?.startupSeconds || 45) ||
    JSON.stringify(draftActions) !== JSON.stringify(project.config?.urlActions ?? []) ||
    environmentDraft !== formatEnvironment(project.config?.environment) || Object.keys(serviceEnvironments).length > 0 ||
    Object.keys(deploymentModes).length > 0 || Object.keys(runtimeSelections).length > 0 || Object.keys(writableHosts).length > 0 || Object.keys(serviceSettings).length > 0 ||
    !!(project.config?.services?.some(service => service.role === 'backend') && JSON.stringify(endpointDraft) !== JSON.stringify(project.config?.backendEndpoint ?? {mode:'local',gatewayMode:'direct',apiPrefix:'/api'}));

  useUnsavedNavigation(isSettingsDirty);
  draftDirty.current = isSettingsDirty;

  const handleDiscardSettings = () => {
    resetSettingsDraft();
    setSettingsError(null);
  };

  const handleSaveSettings = async () => {
    setSettingsError(null);
    if (draftPort < 1025 || draftPort > 65535) {
      setSettingsError(t.portRangeError);
      return;
    }
    for (const service of project.config?.services ?? []) {
      const draft = serviceSettings[service.serviceID];
      if (!draft) continue;
      if (!Number.isInteger(draft.port) || draft.port < 1025 || draft.port > 65535) {
        setSettingsError(`${service.serviceID}: ${t.portRangeError}`);
        return;
      }
      if (!Number.isFinite(draft.cpuCores) || draft.cpuCores <= 0 || draft.cpuCores > 128 || !Number.isInteger(draft.memoryMB) || draft.memoryMB < 1 || draft.memoryMB > 1048576) {
        setSettingsError(`${service.serviceID}: enter valid CPU and RAM limits.`);
        return;
      }
      if (!Number.isInteger(draft.health.expectedStatus) || draft.health.expectedStatus < 100 || draft.health.expectedStatus > 599 || !Number.isInteger(draft.health.startupSeconds) || draft.health.startupSeconds < 5 || draft.health.startupSeconds > 300) {
        setSettingsError(`${service.serviceID}: enter valid health status and startup time.`);
        return;
      }
    }
    if (draftPubMode === "named" && !draftPubHostname.trim()) {
      setSettingsError("Custom domain hostname is required for named publishing mode.");
      return;
    }

    setSettingsSaving(true);
    try {
const originalProjectEnvironment = project.config?.environment ?? {};
      const projectEnvironment = validateEnvironmentEdits(
        originalProjectEnvironment,
        environmentDraft,
        project.config?.services?.flatMap(service => Object.keys(service.secretRefs ?? {})) ?? [],
        project.config?.backendEndpoint?.bindings?.map(binding => binding.envKey) ?? [],
      );
      const fullConfig = projects.ProjectConfig.createFrom({
...project.config,
run: hasServicePair ? project.config!.run : {
          ...project.config?.run,
          projectPath: project.projectPath,
          runtime: draftRuntime,
          scriptName: draftScript.trim(),
          port: draftPort,
          memoryMB: draftMem,
          cpuCores: draftCPU,
        },
        health: {
          path: draftHealthPath.trim() || "/",
          expectedStatus: draftHealthStatus || 200,
          startupSeconds: draftHealthStartup || 45,
        },
        publishing: {
          ...project.config?.publishing,
          mode: draftPubMode,
          connectionID: draftPubMode === "named" ? draftPubConn : "",
          hostname: draftPubMode === "named" ? draftPubHostname.trim() : "",
          ownedTunnel: project.config?.publishing?.ownedTunnel ?? false,
          ownedDNS: project.config?.publishing?.ownedDNS ?? false,
          tunnelID: project.config?.publishing?.tunnelID,
          dnsRecordID: project.config?.publishing?.dnsRecordID,
          accountID: project.config?.publishing?.accountID,
          zoneID: project.config?.publishing?.zoneID,
        },
        frontend: project.config?.frontend,
        ...(project.config?.services?.some(service => service.role === 'backend') ? {backendEndpoint: endpointDraft} : {}),
        urlActions: draftActions,
        environment: projectEnvironment,
        services: project.config?.services?.map(service=>{
          const mode = deploymentModes[service.serviceID];
          const edited = serviceEnvironments[service.serviceID];
          const runtimeSelection = runtimeSelections[service.serviceID];
          const writable = writableHosts[service.serviceID];
          const settings = serviceSettings[service.serviceID];
          if (mode === undefined && !edited && !runtimeSelection && writable === undefined && !settings) return service;
          const next = projects.ServiceConfig.createFrom(service);
          if (settings) {
            next.port = settings.port;
            next.memoryMB = settings.memoryMB;
            next.cpuCores = settings.cpuCores;
            next.health = settings.health;
            if (settings.commandEdited && settings.commandMode === 'custom') {
              if (!settings.executable.trim()) throw new Error(`Enter an executable for ${service.serviceID}'s structured command.`);
              next.recipe = undefined;
              next.devCommand = {executable:settings.executable.trim(),args:settings.args.split('\n').filter((arg,index,all)=>arg!=='' || index<all.length-1)};
            } else if (settings.commandEdited && service.recipe && settings.recipeScript !== service.recipe.devScript) {
              next.recipe = {...service.recipe,devScript:settings.recipeScript};
            }
          }
          if (writable !== undefined && service.docker) next.docker = {...service.docker,writableMountSubpaths:writable.split('\n').map(path=>path.trim()).filter(Boolean),reviewFingerprint:undefined};
          if (runtimeSelection) next.runtimeSelection = runtimeSelection;
          if (mode !== undefined) next.previewKind = mode;
          if (edited) {
            next.envBindings = validateEnvironmentEdits(
          service.envBindings ?? {},
          edited.values,
          [...Object.keys(service.secretRefs ?? {}), ...Object.keys(projectEnvironment)],
          service.role === 'frontend' ? project.config?.backendEndpoint?.bindings?.map(binding => binding.envKey) ?? [] : [],
        );
            next.inheritEnvironment = edited.inherit;
          }
          return next;
        }),
      });

      await UpdateProjectSettings(project.projectID, fullConfig, draftRevision.current);
	      savedPending.current = true;
      setSettingsSuccess(true);
      setTimeout(() => setSettingsSuccess(false), 2000);
      onUpdated?.();
    } catch (err: any) {
      setSettingsError(err?.message || String(err));
    } finally {
      setSettingsSaving(false);
    }
  };

  const handleBack = () => {
    if (isSettingsDirty) {
      if (!confirm(text("Leave without saving your changes?", "Keluar tanpa menyimpan perubahan?"))) {
        return;
      }
    }
    onBack();
  };

  const handleRemoveProject = async () => {
    if (
      !confirm(
        text(`Remove "${project.name}" from PoorCloud? Your files will stay on this computer.`, `Hapus "${project.name}" dari PoorCloud? Berkas di komputer ini tetap ada.`)
      )
    ) {
      return;
    }
    try {
      await RemoveProject(project.projectID);
      await onUpdated?.();
      onBack();
    } catch (err: any) {
      alert(`Failed to remove project: ${err?.message || String(err)}`);
    }
  };

  const hasOwnedPublishingResources = Boolean(
    project.config?.publishing?.ownedTunnel || project.config?.publishing?.ownedDNS,
  );

  const handleCleanupPublishing = async () => {
    if (!confirm(text("Delete the Cloudflare tunnel and DNS records PoorCloud created for this project? You can’t undo this.", "Hapus tunnel Cloudflare dan data DNS yang dibuat PoorCloud untuk proyek ini? Tindakan ini tidak bisa dibatalkan."))) {
      return;
    }
    setCleanupError(null);
    setCleanupSaving(true);
    try {
      await RemoveProjectPublishingResources(project.projectID);
      onUpdated?.();
    } catch (err: any) {
      setCleanupError(err?.message || String(err));
    } finally {
      setCleanupSaving(false);
    }
  };

  const localURL = project.gatewayURL || `http://127.0.0.1:${project.port}`;
  const link = project.config?.frontend;
  const publishing = project.config?.publishing?.mode;
  const publicReady = tunnelStatus === "CONNECTED" && !!project.tunnelURL;
  const processLabel = isStarting ? t.starting : isStopping ? t.stopping : isPartial ? "Partial" : isRunning ? t.statusRunning : project.processStatus === "failed" ? t.statusError : t.statusStopped;
  const action = "inline-flex min-h-10 items-center justify-center gap-2 rounded-lg border border-line bg-raised px-3 text-[13px] font-medium text-fg transition-colors hover:border-line-strong hover:text-accent disabled:opacity-50";

  return (
    <main className={`workspace ${sidebarOpen ? "rail-open" : ""}`}>
      <div className="page-frame text-sm text-fg [overflow-wrap:anywhere]">
        <header className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex min-w-0 flex-1 basis-56 items-center gap-3">
            <button onClick={handleBack} aria-label={t.back} title={t.back} className="grid size-10 shrink-0 place-items-center rounded-lg border border-line bg-surface text-muted transition-colors hover:border-line-strong hover:text-fg">
              <ArrowLeft className="size-4" aria-hidden />
            </button>
            <div className="min-w-0">
              <h1 className="truncate text-[28px] font-semibold tracking-tight leading-tight" title={project.name}>{project.name || t.untitled}</h1>
              <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
                <span className={isPartial ? "text-warn-fg" : isRunning ? "text-ok-fg" : project.processStatus === "failed" ? "text-bad-fg" : ""}>{processLabel}</span>
                {project.framework !== "unknown" && <span>{project.framework}</span>}
                <span>{project.runtime}</span>
              </div>
            </div>
          </div>
          {isStarting || isStopping ? (
            <button disabled className={action}><LoaderCircle className="size-4 motion-safe:animate-spin" aria-hidden />{processLabel}</button>
          ) : isRunning || isPartial ? (
            <button onClick={() => onStop(project.projectID)} className="inline-flex h-10 items-center gap-2 rounded-lg border border-bad/30 bg-bad/10 px-4 font-semibold text-bad-fg transition-colors hover:bg-bad/20">
              <Square className="size-3 fill-current" aria-hidden /> {t.stopAction}
            </button>
          ) : (
            <button onClick={() => onStart(project.projectID)} className="inline-flex h-10 items-center gap-2 rounded-lg bg-accent px-4 font-semibold text-on-accent transition-colors hover:bg-accent-strong">
              <Play className="size-3 fill-current" aria-hidden /> {publishing && publishing !== "off" && !project.config?.services?.length ? text("Start and publish", "Jalankan dan publikasikan") : text("Start locally", "Jalankan lokal")}
            </button>
          )}
        </header>
        <nav aria-label={text("Project sections", "Bagian proyek")} className="my-5 flex flex-wrap gap-x-4 border-b border-line sm:gap-x-6">
          {([ ["overview", text("Overview", "Ringkasan"), Activity], ["settings", text("Settings", "Pengaturan"), Sliders] ] as const).map(([tab, label, Icon]) => (
            <button key={tab} onClick={() => setActiveTab(tab)} aria-current={activeTab === tab ? "page" : undefined}
              className="flex h-11 items-center gap-2 border-b-2 border-transparent text-[13px] font-semibold text-muted transition-colors hover:text-fg aria-[current=page]:border-accent aria-[current=page]:text-accent">
              <Icon className="size-4" aria-hidden />{label}
              {tab === "settings" && isSettingsDirty && <span aria-hidden className="size-1.5 rounded-full bg-warn" />}
            </button>
          ))}
        </nav>
        {onShowLogs && <button className="panel-button mb-3" onClick={onShowLogs}><Terminal size={15} /> {t.terminalTitle}</button>}
        {activeTab === "overview" && (
          <div className="space-y-5">
            {!!project.services?.length && (
              <section className="rounded-2xl border border-line bg-surface px-5 pt-5 pb-2" aria-label={text("Application services", "Layanan aplikasi")}>
                <h2 className="font-semibold text-sm">{text("Services", "Layanan")}</h2>
                {serviceError && <p role="alert" className="mt-2 text-sm text-bad-fg">{serviceError}</p>}
                <ul className="mt-3 divide-y divide-line">
                  {project.services.map(service => {
                    const active = service.status === "running";
                    const applicationRunID = project.runID;
                    const serviceRunID = service.runID;
                    const backend = project.services?.find(item => item.role === "backend");
                    const configuredService = project.config?.services?.find(item => item.serviceID === service.serviceID);
                    const previewKind = configuredService?.previewKind;
                    const configuredBackend = project.config?.services?.find(item => item.role === "backend");
                    const waitingForBackend = service.role === "frontend" && !!configuredBackend && (!backend || backend.status !== "running" || backend.health !== "healthy");
                    const runServiceAction = async (stop: boolean) => {
                      setServiceAction(service.serviceID); setServiceError("");
                      try {
                        if (stop) await StopService(project.projectID, service.serviceID);
                        else if (previewKind) await StartPreview(project.projectID, service.serviceID, project.configRevision);
                        else await StartService(project.projectID, service.serviceID);
                      } catch (error) { if (mounted.current) setServiceError(String(error)); }
                      finally { if (mounted.current) { setServiceAction(null); onUpdated?.(); } }
                    };
                    return <li key={service.serviceID} className="flex flex-wrap items-center justify-between gap-3 py-3">
                      <div className="min-w-0">
                        <p className="text-sm font-medium">{service.serviceID} <span className="font-normal text-muted">({service.role})</span></p>
                        <p className="text-xs text-muted">{service.status} · {service.health}{service.runtimeMode ? ` · ${service.runtimeMode}` : ""} · Port {service.port}</p>
                        {service.error && <p className="mt-1 text-xs text-bad-fg break-words">{service.error}</p>}
                      </div>
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <button type="button" className={action} onClick={()=>void loadServiceHistory(service.serviceID)}>{text(`History: ${service.serviceID}`, `Riwayat: ${service.serviceID}`)}</button>
                        {active && applicationRunID && serviceRunID && service.pid && !service.runtimeMode && configuredService && <button type="button" className={action} disabled={limitBusy || !!serviceAction || !!previewAction || isStopping} onClick={() => {
                          setServiceError("");
                          setLimitImpact(undefined);
                          setLimitDraft({projectID: project.projectID, serviceID: service.serviceID, applicationRunID, serviceRunID, configRevision: project.configRevision, cpuCores: configuredService.cpuCores, memoryMB: configuredService.memoryMB});
                        }}>{text(`Edit ${service.serviceID} limits`, `Ubah batas ${service.serviceID}`)}</button>}
                        {!!previewKind && (
                          <>
                          <button type="button" disabled={!!previewAction || !!serviceAction || isStarting || isStopping}
                            className={action}
                            onClick={async () => {
                              let entry: {serviceID:string;id?:string;phase?:string;previewKind?:string;pending?:Promise<{id:string;phase?:string}>} | undefined;
                              setPreviewAction(service.serviceID); setServiceError("");
                              try {
                                entry = activeBuilds.get(project.projectID);
                                if (!entry) {
                                  entry = {serviceID:service.serviceID,previewKind};
                                  const scheduled = entry;
                                  scheduled.pending = BuildService(project.projectID, service.serviceID, project.configRevision).then(operation => {
                                    if (activeBuilds.get(project.projectID) === scheduled) { scheduled.id = operation.id; scheduled.phase = operation.phase; }
                                    return operation;
                                  });
                                  activeBuilds.set(project.projectID,scheduled);
                                }
                                const operation = entry.pending ? await entry.pending : {id:entry.id!,phase:entry.phase};
                                if (!mounted.current || activeBuilds.get(project.projectID) !== entry) return;
                                entry.id = operation.id; entry.phase = operation.phase; entry.pending = undefined;
                                setBuildOperation({serviceID:service.serviceID,id:operation.id,phase:operation.phase});
                                const finished = await waitForOperation(operation.id);
                                if (finished.status === "failed") {
                                  setServiceError(previewKind === "static" && active
                                    ? `Static build failed; the previous preview remains active. ${finished.message}`
                                    : `Command build failed; the service remains stopped and logs are retained. ${finished.message}`);
                                }
                                onUpdated?.();
                              } catch (error) { setServiceError(String(error)); }
                              finally { if (mounted.current) { if (entry && activeBuilds.get(project.projectID) === entry) activeBuilds.delete(project.projectID); setPreviewAction(null); setBuildOperation(undefined); } }
                            }}>
                            {previewAction === service.serviceID ? `Building… ${buildOperation?.phase || ''}` : service.artifact ? `Build · ${new Date(service.artifact.createdAt).toLocaleString()}` : "Build"}
                          </button>
                          {buildOperation?.serviceID === service.serviceID && <button type="button" className={action} disabled={!!serviceAction || isStarting || isStopping} onClick={async()=>{try{await CancelOperation(buildOperation.id);}catch(error){setServiceError(String(error));}}}>{text("Cancel build", "Batalkan build")}</button>}
                          </>
                        )}
                        {active && previewKind === "static" && service.runtimeMode === "static" && service.artifact && <button type="button" disabled={!!serviceAction || !!previewAction || isStarting || isStopping || waitingForBackend}
                          className={action}
                          onClick={() => void runServiceAction(false)}>
                          {text("Apply build", "Terapkan build")} {service.serviceID}
                        </button>}
                        <button type="button" disabled={!!serviceAction || !!previewAction || isStarting || isStopping || !previewKind && project.processStatus === "stopped" || !active && !previewKind && waitingForBackend}
                          className={action}
                          onClick={() => void runServiceAction(active)}>
                          {serviceAction === service.serviceID ? "Working…" : `${active ? "Stop" : previewKind ? "Preview" : "Start"} ${service.serviceID}`}
                        </button>
                      </div>
                    </li>;
                  })}
                </ul>
                {serviceHistory && <ServiceHistory serviceID={serviceHistory.serviceID} history={serviceHistory.history} loading={!serviceHistory.history && !serviceHistory.error} error={serviceHistory.error} onClose={()=>{historyRequest.current++;setServiceHistory(undefined);}} />}
                {limitDraft && <form className="mt-3 space-y-3 border-t border-line pt-3" onSubmit={async e => {
                  e.preventDefault();
                  if (limitBusy) return;
                  setLimitBusy(true);
                  setServiceError("");
                  try { setLimitImpact(await PrepareLiveLimits(limitDraft)); }
                  catch (err) { setServiceError(String(err)); }
                  finally { setLimitBusy(false); }
                }}>
                  <h3 className="font-semibold">{text(`Limits for ${limitDraft.serviceID}`, `Batas untuk ${limitDraft.serviceID}`)}</h3>
                  <fieldset disabled={limitBusy} className="grid gap-2 sm:grid-cols-2">
                    <label className="grid gap-1">{text("CPU cores", "Inti CPU")}<input className="panel-input" type="number" min="0.01" max="128" step="any" required value={Number.isNaN(limitDraft.cpuCores) ? "" : limitDraft.cpuCores} onChange={e => { setLimitImpact(undefined); setLimitDraft({ ...limitDraft, cpuCores: e.target.valueAsNumber }); }} /></label>
                    <label className="grid gap-1">RAM (MB)<input className="panel-input" type="number" min="1" max="1048576" required value={Number.isNaN(limitDraft.memoryMB) ? "" : limitDraft.memoryMB} onChange={e => { setLimitImpact(undefined); setLimitDraft({ ...limitDraft, memoryMB: e.target.valueAsNumber }); }} /></label>
                  </fieldset>
                  {limitImpact && <dl className="grid gap-1 text-sm text-muted" aria-live="polite">
                    <div className="flex flex-wrap gap-2"><dt>CPU</dt><dd>{limitImpact.currentCPUCores} to {limitDraft.cpuCores} cores ({limitImpact.cpu})</dd></div>
                    <div className="flex flex-wrap gap-2"><dt>RAM</dt><dd>{limitImpact.currentMemoryMB} to {limitDraft.memoryMB} MB ({limitImpact.memory})</dd></div>
                  </dl>}
                  <div className="flex flex-wrap gap-2">
                    <button type="button" className={action} disabled={limitBusy} onClick={() => { setLimitDraft(undefined); setLimitImpact(undefined); setServiceError(""); }}>{text("Cancel", "Batal")}</button>
                    {!limitImpact && <button type="submit" className={action} disabled={limitBusy}>{text("Review changes", "Tinjau perubahan")}</button>}
                    {(limitImpact?.cpu === "live" || limitImpact?.memory === "live") && <button type="button" className={action} disabled={limitBusy} onClick={() => void applyLimits(false)}>{text("Apply without restarting", "Terapkan tanpa memulai ulang")}</button>}
                    {limitImpact && (limitImpact.cpu !== "unchanged" || limitImpact.memory !== "unchanged") && <button type="button" className={action} disabled={limitBusy} onClick={() => void applyLimits(true)}>{text(`Apply and restart ${limitDraft.serviceID}`, `Terapkan dan mulai ulang ${limitDraft.serviceID}`)}</button>}
                  </div>
                </form>}
              </section>
            )}

            <ProjectActivity key={project.projectID} projectID={project.projectID} />
            {!!project.config?.services?.length && <section className="rounded-xl border border-line bg-surface p-4 space-y-3">
              <h3 className="font-semibold">{text("Deploy from Git", "Deploy dari Git")}</h3>
              <form className="grid gap-2 sm:grid-cols-3" onSubmit={e=>{e.preventDefault();void reviewGit();}}>
                <fieldset disabled={gitBusy} className="grid gap-1"><legend>{text("Services to deploy", "Layanan yang akan di-deploy")}</legend>{project.config.services.map(service=><label key={service.serviceID} className="flex items-center gap-2"><input type="checkbox" checked={gitServices.includes(service.serviceID)} onChange={e=>{setGitReview(undefined);setGitServices(old=>e.target.checked?[...old,service.serviceID]:old.filter(id=>id!==service.serviceID));}}/>{service.serviceID}</label>)}</fieldset>
<label className="grid gap-1">{text("Remote", "Remote Git")}<input className="panel-input" required disabled={gitBusy} value={gitRemote} onChange={e=>{setGitReview(undefined);setGitRemote(e.target.value);}}/></label>
<label className="grid gap-1">{text("Branch", "Cabang")}<input className="panel-input" required disabled={gitBusy} value={gitBranch} onChange={e=>{setGitReview(undefined);setGitBranch(e.target.value);}}/></label>
<button type="submit" className="panel-button" disabled={gitBusy||!gitServices.length}>{gitBusy?text('Working…','Memproses…'):text('Fetch and review','Ambil dan tinjau')}</button>
              </form>
              {gitReview && <div className="space-y-2 border-t border-line pt-3">
                <p className="text-muted break-all">{gitReview.root} · {gitReview.branch}</p>
                <p className="font-mono break-all">{gitReview.current} → {gitReview.incoming}</p>
                {gitReview.changeSummary && <textarea readOnly rows={6} wrap="soft" aria-label={text("Incoming file changes", "Perubahan berkas yang masuk")} className="max-h-48 overflow-auto rounded border border-line p-2 font-mono text-xs" value={gitReview.changeSummary} />}
                {!!gitReview.dependencyInstalls?.length && <p className="text-muted break-words">{text("Dependency installs with lifecycle scripts disabled", "Instalasi dependensi dengan skrip siklus hidup dinonaktifkan")}: {gitReview.dependencyInstalls.join('; ')}.</p>}
                <p className="text-warn-fg">{text("Update only if Git can fast-forward without changing local work. Shared files can affect other services. Build and restart order:", "Perbarui hanya jika Git bisa melakukan fast-forward tanpa mengubah pekerjaan lokal. Berkas bersama dapat memengaruhi layanan lain. Urutan build dan mulai ulang:")} {gitReview.serviceIDs.join(', ')}.</p>
                <button type="button" className="panel-button panel-primary" disabled={gitBusy} onClick={()=>void deployGit()}>{gitReview.current===gitReview.incoming?text('Deploy checked-out revision','Deploy revisi yang sedang diperiksa'):text('Approve pull and deploy','Setujui pull dan deploy')}</button>
              </div>}
              {gitMessage&&<p role="status" className="break-words">{gitMessage}</p>}
            </section>}
            {!!project.config?.urlActions?.length && <section className="rounded-xl border border-line bg-surface p-4 space-y-2">
              <h3 className="font-semibold">{text('Endpoint actions', 'Tindakan endpoint')}</h3>
<button type="button" className="panel-button" disabled={actionsBusy} onClick={()=>void runURLActions()}>{actionsBusy ? text('Running…', 'Sedang berjalan…') : text('Run pending URL actions', 'Jalankan tindakan URL tertunda')}</button>
              {actionError && <p role="alert" className="text-bad-fg">{actionError}</p>}
              {actionResults.map(result=>{
                const config=project.config?.urlActions?.find(action=>action.id===result.id);
                return <div key={result.id} className="space-y-2">
                  <p role="status" className="break-all">{config?.key || config?.destination || result.id} · {result.status} {result.message}</p>
                  {result.status==='unknown' && config && <div className="flex flex-wrap gap-2">
                    {config.kind==='env' && <p className="basis-full break-all">{text('Check the value before retrying. A retry replaces the current value in this file:', 'Periksa nilainya sebelum mencoba lagi. Percobaan ulang mengganti nilai saat ini di berkas:')} {config.path}</p>}
                    <button type="button" className="panel-button" disabled={actionsBusy} onClick={()=>void reconcileURLAction(result,true)}>{config.kind==='env' ? text('Verified updated','Sudah diperbarui') : text('Verified delivered','Sudah terkirim')}</button>
                    <button type="button" className="panel-button" disabled={actionsBusy} onClick={()=>void reconcileURLAction(result,false)}>{config.kind==='env' ? text('Verified not updated','Belum diperbarui') : text('Verified not delivered','Belum terkirim')}</button>
                  </div>}
                </div>;
              })}
            </section>}
            {project.needsAttention && (
              <div className="flex items-start gap-3 rounded-xl border border-warn/30 bg-warn/10 p-4 text-[13px] text-warn-fg" role="alert">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
                <div>
                  <p className="font-bold">{t.projectNeedsAttention}</p>
                  <p className="mt-1 text-muted">{project.attentionReason || "Check the project folder and runtime before starting it."}</p>
                </div>
              </div>
            )}
            <section aria-label={text("Connections", "Koneksi")} className="divide-y divide-line rounded-2xl border border-line bg-surface px-4 sm:px-5">
              <div className="flex flex-wrap items-center justify-between gap-3 py-4">
                <div className="flex min-w-0 items-start gap-3">
                  <Monitor aria-hidden className="mt-0.5 size-4 shrink-0 text-muted" />
                  <div>
                    <h2 className="font-semibold">{text("Local site", "Situs lokal")}</h2>
                    <p className="mt-1 font-mono text-xs text-muted">{localURL}</p>
                  </div>
                </div>
                {(isRunning || project.gatewayURL) && <a href={localURL} onClick={event => {event.preventDefault(); BrowserOpenURL(localURL);}} className={action}>
                  {text("Open local site", "Buka situs lokal")} <ExternalLink className="size-4" aria-hidden />
                </a>}
              </div>
              <PublicationControls key={project.projectID} project={project} onUpdated={onUpdated} />
              {!publishing || publishing === "off" ? (
                <div className="flex flex-wrap items-center justify-between gap-3 py-4">
                  <div className="flex items-center gap-3"><Globe className="size-4 text-muted" aria-hidden />{text("No public tunnel", "Tidak ada tunnel publik")}</div>
                  <button onClick={() => setActiveTab("settings")} className={action}>{text("Set up public access", "Atur akses publik")}</button>
                </div>
              ) : (
                <div className="flex flex-wrap items-center justify-between gap-3 py-4">
                  <div className="min-w-0 flex-1 basis-60">
                    <div className="flex flex-wrap items-center gap-2 text-xs text-muted">
                      <StatusDot status={tunnelStatus} label={tunnelLabel} showLabel={false} />
                      {t.publicUrlLabel} · {tunnelLabel}
                    </div>
                    {publicReady && <a href={project.tunnelURL} onClick={event => {event.preventDefault(); BrowserOpenURL(project.tunnelURL);}} className="mt-1 block font-mono text-[13px] text-accent underline-offset-4 hover:underline">{project.tunnelURL}</a>}
                  </div>
                  {publicReady && <>
                    <div className="flex flex-wrap gap-2">
                      <button type="button" onClick={handleCopy} className={action}>
                        {copied ? <Check className="size-4 text-ok-fg" aria-hidden /> : <Copy className="size-4" aria-hidden />}{copied ? t.copied : t.copy}
                      </button>
                      <button type="button" onClick={() => BrowserOpenURL(project.tunnelURL)} className={action}><ExternalLink className="size-4" aria-hidden />{t.open}</button>
                      <button type="button" onClick={() => setShowQR(!showQR)} aria-expanded={showQR} className={action}><QrCode className="size-4" aria-hidden />{text("Share QR", "Bagikan QR")}</button>
                    </div>
                    {copyError && <p role="alert" className="w-full text-bad-fg">{copyError}</p>}
                    {showQR && <figure className="flex w-full flex-col items-center gap-2 py-2">
                      <QRCodeSVG value={project.tunnelURL} size={156} marginSize={4} title="Public URL" />
                      <figcaption className="text-xs text-muted">{text("Scan to open on mobile", "Pindai untuk membuka di ponsel")}</figcaption>
                    </figure>}
                  </>}
                </div>
              )}
              <div className="flex flex-wrap items-center justify-between gap-3 py-4">
                <div className="flex min-w-0 flex-1 basis-60 items-start gap-3">
                  <svg className="mt-0.5 size-4 shrink-0 fill-current" aria-hidden viewBox="0 0 16 16"><path d="M8 1 16 15H0Z" /></svg>
                  <div className="min-w-0">
                    <h2 className="font-semibold">Vercel frontend</h2>
                    <p className="mt-1 text-xs text-muted">{link ? <><code>{link.projectID}</code> · {link.target} · <code>{link.envKey}</code> · {link.autoSync ? "Auto-sync" : "Manual sync"}</> : "Not connected"}</p>
                    {link && project.frontendStatus && <p className="mt-1 text-xs text-muted" role="status">Deployment: {project.frontendStatus}</p>}
                  </div>
                </div>
                <button onClick={() => setShowFrontendModal(true)} className={action}>{link ? t.frontendManage : t.connectFrontend}</button>
              </div>
            </section>
            <dl className="grid grid-cols-2 gap-4 rounded-2xl border border-line bg-surface px-5 py-4 md:grid-cols-4">
              {[[t.portLabel, `:${project.port}`], [t.devScript, project.scriptName || "dev"], [t.memoryLimit, `${memoryLimitMB ?? "—"} MB`], [t.cpuCores, `${cpuCores ?? "—"} cores`]].map(([label,value]) => (
                <div key={label}><dt className="text-xs text-muted">{label}</dt><dd className="mt-1 font-mono font-medium tabular-nums">{value}</dd></div>
              ))}
            </dl>
            {!isRunning && !isPartial && !isStarting && !isStopping && <p className="text-[13px] text-muted">{t.startToSeeStats}</p>}

            {/* Live Charts */}
            {isRunning && (
              <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
                <ResourceChart
                  type="ram"
                  limit={memoryLimitMB}
                  projectID={project.projectID}
                  runID={project.runID}
                  title={t.memoryChart}
                  limitLabel={t.limitLabelMb(memoryLimitMB)}
                  limitsStatus={project.limitsStatus}
                />
                <ResourceChart
                  type="cpu"
                  limit={cpuLimitPct}
                  projectID={project.projectID}
                  runID={project.runID}
                  title={t.cpuChart}
                  limitLabel={t.limitLabelPct(cpuLimitPct)}
                  limitsStatus={project.limitsStatus}
                />
              </div>
            )}
          </div>
        )}

        {/* SETTINGS TAB */}
        {activeTab === "settings" && (
          <div className="space-y-5 text-[13px] [&_button]:min-h-10">
            {settingsLocked && (
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-warn/30 bg-warn/10 p-4 text-warn-fg">
                <div className="flex items-center gap-2">
                  <AlertTriangle className="h-4 w-4 shrink-0" />
                  <span>{t.stopBeforeEdit}</span>
                </div>
                <button
                  type="button"
                  onClick={() => onStop(project.projectID)}
                  className="rounded-lg bg-bad/20 border border-bad/30 px-3 py-1.5 text-bad-fg hover:bg-bad/30 font-bold"
                >
                  {text("Stop to edit", "Hentikan untuk mengedit")}
                </button>
              </div>
            )}

            {settingsError && (
              <div role="alert" className="rounded-lg border border-bad/30 bg-bad/10 p-3 text-bad-fg">
                {settingsError}
              </div>
            )}

            {/* Section 1: Run Settings */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-4">
              <h3 className="text-base font-semibold text-fg">{text("Run settings", "Pengaturan proses")}</h3>
              {hasServicePair && <p className="text-muted">{text("Set the run mode for each service below.", "Atur mode tiap layanan di bawah.")}</p>}
              {hasServicePair && project.config?.services?.map(service => {
                const saved = serviceSettings[service.serviceID];
                const draft = saved ?? {
                  port:service.port, memoryMB:service.memoryMB, cpuCores:service.cpuCores, health:service.health ?? {path:'/',expectedStatus:200,startupSeconds:45},
                  commandMode:service.recipe ? 'recipe' : 'custom', commandEdited:false,
                  executable:service.recipe ? '' : service.devCommand?.executable ?? '',
                  args:service.recipe ? '' : service.devCommand?.args?.join('\n') ?? '',
                  recipeScript:service.recipe?.devScript ?? '',
                };
                const update = (patch:Partial<typeof draft>) => setServiceSettings(old=>({...old,[service.serviceID]:{...draft,...patch}}));
                return <fieldset key={service.serviceID} disabled={settingsLocked || settingsSaving} className="space-y-3 rounded-xl border border-line p-4">
                  <legend className="px-1 font-semibold">{service.serviceID} ({service.role})</legend>
                  <div className="grid gap-3 sm:grid-cols-3">
                    <label className="grid gap-1">{service.serviceID} port<input aria-label={`${service.serviceID} port`} className="panel-input" type="number" min={1025} max={65535} required value={draft.port} onChange={e=>update({port:e.target.valueAsNumber})}/></label>
                    <label className="grid gap-1">{service.serviceID} RAM limit (MB)<input aria-label={`${service.serviceID} RAM limit (MB)`} className="panel-input" type="number" min={1} max={1048576} required value={draft.memoryMB} onChange={e=>update({memoryMB:e.target.valueAsNumber})}/></label>
                    <label className="grid gap-1">{service.serviceID} CPU limit (cores)<input aria-label={`${service.serviceID} CPU limit (cores)`} className="panel-input" type="number" min={0.01} max={128} step="any" required value={draft.cpuCores} onChange={e=>update({cpuCores:e.target.valueAsNumber})}/></label>
                  </div>
                  <div className="grid gap-3 sm:grid-cols-3">
                    <label className="grid gap-1">{service.serviceID} health path<input aria-label={`${service.serviceID} health path`} className="panel-input" value={draft.health.path} onChange={e=>update({health:{...draft.health,path:e.target.value}})}/></label>
                    <label className="grid gap-1">{service.serviceID} expected HTTP status<input className="panel-input" type="number" min={100} max={599} value={draft.health.expectedStatus} onChange={e=>update({health:{...draft.health,expectedStatus:e.target.valueAsNumber}})}/></label>
                    <label className="grid gap-1">{service.serviceID} startup seconds<input className="panel-input" type="number" min={5} max={300} value={draft.health.startupSeconds} onChange={e=>update({health:{...draft.health,startupSeconds:e.target.valueAsNumber}})}/></label>
                  </div>
                  {service.recipe && service.runtimeKind !== 'docker' && <label className="grid gap-1">{service.serviceID} command source<select aria-label={`${service.serviceID} command source`} className="panel-input" value={draft.commandMode} onChange={e=>update({commandMode:e.target.value as 'recipe'|'custom',commandEdited:true})}><option value="recipe">Recipe: {service.recipe.id}</option><option value="custom">Structured command</option></select></label>}
                  {service.runtimeKind !== 'docker' && draft.commandMode === 'recipe' && service.recipe?.id === 'node-package' && <label className="grid gap-1">{service.serviceID} recipe development script<input className="panel-input" value={draft.recipeScript} placeholder="dev" onChange={e=>update({recipeScript:e.target.value,commandEdited:true})}/></label>}
                  {service.runtimeKind !== 'docker' && draft.commandMode === 'custom' && <div className="grid gap-3 sm:grid-cols-2">
                    <label className="grid gap-1">{service.serviceID} development command executable<input aria-label={`${service.serviceID} development command executable`} className="panel-input font-mono" value={draft.executable} onChange={e=>update({executable:e.target.value,commandEdited:true})}/></label>
                    <label className="grid gap-1">{service.serviceID} development command arguments<textarea aria-label={`${service.serviceID} development command arguments`} rows={2} className="panel-input font-mono" value={draft.args} onChange={e=>update({args:e.target.value,commandEdited:true})}/></label>
                  </div>}
                </fieldset>;
              })}

              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div>
                  <label htmlFor="project-Port" className="block text-xs font-medium text-muted">{text("Port", "Port proyek")}</label>
                  <input id="project-Port"
                    type="number"
                    disabled={settingsLocked || hasServicePair}
                    value={draftPort}
                    onChange={(e) => setDraftPort(Number(e.target.value))}
                    className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50"
                  />
                </div>
                <div>
                  <label htmlFor="project-Script" className="block text-xs font-medium text-muted">{text("Development script", "Skrip pengembangan")}</label>
                  <select id="project-Script"
                    disabled={settingsLocked || !legacyRuntimeEditable}
                    value={draftScript}
                    onChange={(e) => setDraftScript(e.target.value)}
                    className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50"
                  >
                    {availableScripts.map((s) => (
                      <option key={s} value={s}>
                        {s}
                      </option>
                    ))}
                  </select>
                </div>
              </div>

              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div>
                  <label htmlFor="project-Runtime" className="block text-xs font-medium text-muted">Runtime</label>
                  <select id="project-Runtime"
                    disabled={settingsLocked || !legacyRuntimeEditable}
                    value={draftRuntime}
                    onChange={(e) => {
                      setDraftRuntime(e.target.value);
                      if (singleService) setRuntimeSelections(old => {
                        const next = {...old};
                        if (singleService.runtimeSelection?.source === 'managed') next[singleService.serviceID] = {source:'system'};
                        else delete next[singleService.serviceID];
                        return next;
                      });
                    }}
                    className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50"
                  >
                    <option value="node">Node.js</option>
                    <option value="bun">Bun</option>
                    {!['node','bun'].includes(draftRuntime) && <option value={draftRuntime}>{draftRuntime}</option>}
                  </select>
                </div>
                <div>
                  <label htmlFor="project-Mem" className="block text-xs font-medium text-muted">
                    {text("RAM limit (MB)", "Batas RAM (MB)")}
                  </label>
                  <input id="project-Mem"
                    type="number"
                    disabled={settingsLocked || hasServicePair}
                    value={draftMem}
                    onChange={(e) => setDraftMem(Number(e.target.value))}
                    className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50"
                  />
                </div>
              </div>

              <div>
                <label htmlFor="project-CPU" className="block text-xs font-medium text-muted">
                  {text("CPU limit (cores)", "Batas CPU (inti)")}: {draftCPU}
                </label>
                <input id="project-CPU"
                  type="range"
                  min={0.25}
                  max={8}
                  step={0.25}
                  disabled={settingsLocked || hasServicePair}
                  value={draftCPU}
                  onChange={(e) => setDraftCPU(Number(e.target.value))}
                  className="mt-2 w-full accent-accent disabled:opacity-50"
                />
              </div>

            </div>

            {/* Section 2: Local Health Check */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-4">
              <h3 className="text-base font-semibold text-fg">{text("Local health check", "Pemeriksaan lokal")}</h3>
              <p className="text-xs text-muted">
                {text("Check that the local server responds before opening a tunnel.", "Periksa respons server lokal sebelum membuka tunnel.")}
              </p>

              <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
                <div>
                  <label htmlFor="project-HealthPath" className="block text-xs font-medium text-muted">{text("Path to check", "Jalur yang diperiksa")}</label>
                  <input id="project-HealthPath"
                    type="text"
                    disabled={settingsLocked || hasServicePair}
                    value={draftHealthPath}
                    onChange={(e) => setDraftHealthPath(e.target.value)}
                    placeholder="/"
                    className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                  />
                </div>
                <div>
                  <label htmlFor="project-HealthStatus" className="block text-xs font-medium text-muted">{text("Expected HTTP status", "Status HTTP yang diharapkan")}</label>
                  <input id="project-HealthStatus"
                    type="number"
                    disabled={settingsLocked || hasServicePair}
                    value={draftHealthStatus}
                    onChange={(e) => setDraftHealthStatus(Number(e.target.value))}
                    placeholder="200"
                    className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                  />
                </div>
                <div>
                  <label htmlFor="project-HealthStartup" className="block text-xs font-medium text-muted">{text("Startup time allowed (seconds)", "Batas waktu mulai (detik)")}</label>
                  <input id="project-HealthStartup"
                    type="number"
                    min={5}
                    max={300}
                    disabled={settingsLocked || hasServicePair}
                    value={draftHealthStartup}
                    onChange={(e) => setDraftHealthStartup(Number(e.target.value))}
                    placeholder="45"
                    className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                  />
                </div>
              </div>
            </div>

            {!!project.config?.services?.some(service => service.role === 'backend') && <GatewaySettings value={endpointDraft} disabled={settingsLocked || settingsSaving} onChange={value => { invalidateEnvironmentReview(); draftDirty.current = true; setEndpointDraft(value); }} />}
            {!!project.config?.services?.length && <section className="space-y-3 rounded-xl border border-line bg-surface p-4">
              <h3 className="font-semibold">{text("Service deployment modes", "Mode penerapan layanan")}</h3>
              <p className="text-muted">{text("Changing settings invalidates saved builds. Build again before starting static or production services.", "Perubahan pengaturan membatalkan build tersimpan. Build ulang sebelum menjalankan layanan statis atau produksi.")}</p>
              {project.config.services.map(service => {
                const current = service.previewKind ?? '';
                const staticMode = service.role !== 'backend' && !!service.outputDir && !!(service.buildCommand || service.recipe?.buildScript);
                const productionMode = service.recipe?.id === 'go' || !!(service.recipe?.buildScript && service.recipe.previewScript) || !!(service.buildCommand && service.previewCommand);
                return <label key={service.serviceID} className="grid gap-1">
{text(`${service.serviceID} deployment mode`, `Mode penerapan ${service.serviceID}`)}
                  <select className="panel-input" disabled={settingsLocked || settingsSaving || service.runtimeKind === 'docker'} value={deploymentModes[service.serviceID] ?? current} onChange={e => {
                    const mode = e.target.value;
                    setDeploymentModes(old => {
                      const next = {...old};
                      if (mode === current) delete next[service.serviceID];
                      else next[service.serviceID] = mode;
                      return next;
                    });
                  }}>
                    <option value="">{service.recipe ? text("Development", "Pengembangan") : text("Custom command", "Perintah khusus")}</option>
                    {(staticMode || current === 'static') && <option value="static">{text("Static hosting", "Hosting statis")}</option>}
                    {(productionMode || current === 'command') && <option value="command">{text("Production server", "Server produksi")}</option>}
                  </select>
                </label>;
              })}
            </section>}

            {project.config?.services?.some(service => service.runtimeKind !== 'docker' && service.runtime && service.runtime !== 'custom') && <section className="space-y-3 rounded-xl border border-line bg-surface p-4">
              <div className="flex flex-wrap items-center justify-between gap-2"><h3 className="font-semibold">{text("Service runtimes", "Runtime layanan")}</h3><button type="button" className="panel-button" onClick={runtimeInventory.refresh}>{text("Refresh runtimes", "Muat ulang runtime")}</button></div>
              <p className="text-muted">{text("Select an installed version for each service. Changes apply to the next build or launch.", "Pilih versi terpasang untuk setiap layanan. Perubahan berlaku pada build atau peluncuran berikutnya.")}</p>
              {project.config.services.map(service => {
                const draft = runtimeSelections[service.serviceID];
                const selection = {...service,runtime:singleService && legacyRuntimeEditable ? draftRuntime : service.runtime,runtimeSelection:draft ?? service.runtimeSelection};
                return <div key={service.serviceID}>
                  <RuntimeSelection service={selection} inventory={runtimeInventory} disabled={settingsLocked || settingsSaving} onChange={value => setRuntimeSelections(old => {
                    const next = {...old};
                    const previous = service.runtimeSelection;
                    if (value.source === (previous?.source ?? 'system') && value.catalogID === previous?.catalogID) delete next[service.serviceID];
                    else next[service.serviceID] = value;
                    return next;
                  })}/>
                  {draft && <p className="text-muted">{text("Will use:", "Akan menggunakan:")} {runtimeChoice(selection,runtimeInventory,t).label}</p>}
                </div>;
              })}
            </section>}

            {/* Section 3: Publishing & Remote Access */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-4">
              <h3 className="text-base font-semibold text-fg">{text("Public access", "Akses publik")}</h3>
              <p className="text-xs text-muted">
                {text("A custom domain requires a Cloudflare connection.", "Domain sendiri memerlukan koneksi Cloudflare.")}
              </p>

              <div>
                <label htmlFor="project-PubMode" className="block text-xs font-medium text-muted">{text("Access type", "Jenis akses")}</label>
                <select id="project-PubMode"
                  disabled={settingsLocked}
                  value={draftPubMode}
                  onChange={(e) => setDraftPubMode(e.target.value as "off" | "temporary" | "named")}
                  className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                >
                  <option value="off">{text("Local only (127.0.0.1)", "Lokal saja (127.0.0.1)")}</option>
                  <option value="temporary">{text("Temporary public URL (trycloudflare.com)", "URL publik sementara (trycloudflare.com)")}</option>
                  <option value="named">{text("Custom domain (Cloudflare Tunnel)", "Domain sendiri (Cloudflare Tunnel)")}</option>
                </select>
              </div>

              {draftPubMode === "named" && (
                <div className="space-y-3 pt-2 border-t border-line">
                  <div>
                    <label htmlFor="project-PubConn" className="block text-xs font-medium text-muted">{text("Cloudflare connection", "Koneksi Cloudflare")}</label>
                    {cfConnections.length > 0 ? (
                      <select id="project-PubConn"
                        disabled={settingsLocked}
                        aria-label={text("Cloudflare connection", "Koneksi Cloudflare")}
                        value={draftPubConn}
                        onChange={(e) => setDraftPubConn(e.target.value)}
                        className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                      >
                        {cfConnections.map((c) => (
                          <option key={c.connectionID} value={c.connectionID}>
                            {c.displayName ? `${c.displayName} (${c.connectionID})` : c.connectionID}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <p className="mt-1 text-xs text-bad-fg">
                        {text("Add a Cloudflare API token in Settings first.", "Tambahkan token API Cloudflare di Pengaturan terlebih dahulu.")}
                      </p>
                    )}
                  </div>

                  <div>
                    <label htmlFor="project-PubHostname" className="block text-xs font-medium text-muted">{text("Custom hostname", "Nama host khusus")}</label>
                    <input id="project-PubHostname"
                      type="text"
                      disabled={settingsLocked}
                      value={draftPubHostname}
                      onChange={(e) => setDraftPubHostname(e.target.value)}
                      aria-label={text("Custom hostname", "Nama host khusus")}
                      placeholder="api.example.com"
                      className="mt-1.5 h-10 w-full min-w-0 rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none disabled:opacity-50 font-mono text-xs"
                    />
                  </div>
                </div>
              )}

              {draftPubMode === "named" && <p className="text-sm text-muted">{text("Saving verifies the domain and resolves its Cloudflare account. The token needs zone-read, DNS-edit and tunnel permissions.", "Saat disimpan, domain akan diverifikasi dan akun Cloudflare ditentukan. Token memerlukan izin baca zona, edit DNS, dan tunnel.")}</p>}
              {draftPubMode === "temporary" && (
                <p className="text-xs text-muted italic">
                  {text("Publish explicitly to request a temporary trycloudflare.com URL. Starting locally keeps services private.", "Publikasikan secara eksplisit untuk meminta URL trycloudflare.com sementara. Menjalankan secara lokal menjaga layanan tetap privat.")}
                </p>
              )}
              {draftPubMode === "off" && (
                <p className="text-xs text-muted italic">
                  {text("The service will bind only to localhost. No external traffic will reach your machine.", "Layanan hanya akan terikat ke localhost. Tidak ada trafik eksternal yang akan mencapai komputer Anda.")}
                </p>
              )}
            </div>

            {/* Section 4: Frontend Integrations */}
            <div className="rounded-2xl border border-line bg-surface p-5 space-y-3">
              <h3 className="text-base font-semibold text-fg">{text("Integrations", "Integrasi")}</h3>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <span className="font-bold text-fg">{text("Vercel Frontend Connection", "Koneksi frontend Vercel")}</span>
                  <p className="text-xs text-muted">
                    {project.config?.frontend
                      ? text(`Linked to project ${project.config.frontend.projectID} (${project.config.frontend.target})`, `Terhubung ke proyek ${project.config.frontend.projectID} (${project.config.frontend.target})`)
                      : text("Not currently linked to any Vercel deployment", "Belum terhubung ke deployment Vercel mana pun")}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => setShowFrontendModal(true)}
                  className="rounded-lg border border-accent/30 bg-accent/10 px-3 py-1.5 text-accent hover:bg-accent/20 font-bold"
                >
                  {project.config?.frontend ? text("Manage connection", "Kelola koneksi") : text("Connect Vercel", "Hubungkan Vercel")}
                </button>
              </div>
            </div>

            <section className="space-y-3 rounded-xl border border-line bg-surface p-4">
              <h3 className="font-semibold">{text("Endpoint change actions", "Tindakan perubahan endpoint")}</h3>
              <p className="text-muted">{text("Run only after a public endpoint passes its health check. Environment changes edit an existing exact key in an authorized workspace. Webhooks receive only the verified URL.", "Jalankan hanya setelah endpoint publik lolos pemeriksaan kesehatan. Perubahan variabel hanya mengedit kunci persis yang sudah ada di ruang kerja berizin. Webhook hanya menerima URL terverifikasi.")}</p>
              {draftActions.map((item,index)=><fieldset key={item.id} disabled={settingsLocked||settingsSaving} className="grid gap-2 rounded-lg border border-line p-3">
                <label className="grid gap-1">{text("Action", "Tindakan")}<select className="panel-input" value={item.kind} onChange={e=>setDraftActions(old=>old.map((a,i)=>i===index?{...a,kind:e.target.value}:a))}><option value="env">{text("Update environment file", "Perbarui berkas variabel lingkungan")}</option><option value="webhook">{text("HTTPS webhook", "Webhook HTTPS")}</option></select></label>
                {item.kind==='env'?<><label className="grid gap-1">{text("Absolute environment file", "Berkas variabel lingkungan (jalur absolut)")}<input className="panel-input" value={item.path??''} onChange={e=>setDraftActions(old=>old.map((a,i)=>i===index?{...a,path:e.target.value}:a))}/></label><label className="grid gap-1">{text("Exact variable key", "Kunci variabel persis")}<input className="panel-input" value={item.key??''} onChange={e=>setDraftActions(old=>old.map((a,i)=>i===index?{...a,key:e.target.value}:a))}/></label></>:<label className="grid gap-1">{text("Webhook HTTPS URL", "URL webhook HTTPS")}<input className="panel-input" type="url" value={item.destination??''} onChange={e=>setDraftActions(old=>old.map((a,i)=>i===index?{...a,destination:e.target.value}:a))}/></label>}
                <button type="button" className="panel-button" onClick={()=>setDraftActions(old=>old.filter(a=>a.id!==item.id))}>{text("Remove action", "Hapus tindakan")}</button>
              </fieldset>)}
              <button type="button" className="panel-button" disabled={settingsLocked||settingsSaving||draftActions.length>=16} onClick={()=>setDraftActions(old=>[...old,{id:crypto.randomUUID(),kind:'env'}])}>{text("Add URL action", "Tambah tindakan URL")}</button>
            </section>

            {!!project.config?.services?.length && <section className="space-y-3 rounded-xl border border-line bg-surface p-4">
              <h3 className="font-semibold">{text("Environment variables", "Variabel lingkungan")}</h3>
              <p className="text-muted">{text("For opted-in services: global defaults, then project values, then service overrides. Store credentials in Vault, not here. Browser builds can expose non-secret values.", "Untuk layanan yang ikut serta: nilai bawaan global, lalu nilai proyek, lalu penggantian per layanan. Simpan kredensial di Vault, bukan di sini. Build browser dapat mengekspos nilai non-rahasia.")}</p>
              <label className="grid gap-1">{text("Project variables (NAME=value)", "Variabel proyek (NAME=value)")}<textarea rows={3} className="panel-input font-mono" value={environmentDraft} disabled={settingsLocked} onChange={e=>{invalidateEnvironmentReview();setEnvironmentDraft(e.target.value);}}/></label>
              <button type="button" className="panel-button" disabled={settingsLocked || settingsSaving} onClick={async()=>{
                setEnvironmentReviewError('');
                try {
                  const current = parseEnvironment(environmentDraft);
                  const imported = await PickEnvironmentImport();
                  if (!imported) return;
                  const keys = new Set(Object.keys(current).map(key=>key.toUpperCase()));
                  if (Object.keys(imported).some(key=>keys.has(key.toUpperCase()))) throw new Error('Imported keys overlap this draft. Remove those assignments before importing.');
                  invalidateEnvironmentReview();
                  setEnvironmentDraft(formatEnvironment({...current,...imported}));
                } catch (err) { setEnvironmentReviewError(String(err)); }
              }}>{text("Import non-secret .env into draft", "Impor .env tanpa rahasia ke draf")}</button>
              {project.config.services.map(service=>{
                const draft=serviceEnvironments[service.serviceID]??{inherit:Boolean(service.inheritEnvironment),values:formatEnvironment(service.envBindings ?? {})};
                return <fieldset key={service.serviceID} className="space-y-2 rounded-lg border border-line p-3" disabled={settingsLocked}><legend className="px-1 font-semibold">{service.serviceID}</legend>
                  <label className="flex items-center gap-2"><input type="checkbox" checked={draft.inherit} onChange={e=>{invalidateEnvironmentReview();setServiceEnvironments({...serviceEnvironments,[service.serviceID]:{...draft,inherit:e.target.checked}});}}/>{text("Inherit global and project variables", "Warisi variabel global dan proyek")}</label>
                  <label className="grid gap-1">{text(`${service.serviceID} overrides (NAME=value)`, `Penggantian ${service.serviceID} (NAME=value)`)}<textarea rows={3} className="panel-input font-mono" value={draft.values} onChange={e=>{invalidateEnvironmentReview();setServiceEnvironments({...serviceEnvironments,[service.serviceID]:{...draft,values:e.target.value}});}}/></label>
<EnvironmentFileUpdate projectID={project.projectID} serviceID={service.serviceID} revision={project.configRevision} keys={savedEnvironmentKeys(service, project.config)} disabled={isSettingsDirty || settingsLocked || settingsSaving}/>
                  <button type="button" className="panel-button" onClick={()=>void reviewEnvironment(service)}>{text(`Review ${service.serviceID} variable sources`, `Tinjau sumber variabel ${service.serviceID}`)}</button>
                  {environmentImpact?.serviceID===service.serviceID && <p role="status" className="text-muted">{environmentImpact.browserBuild ? text(`Rebuild ${service.serviceID} after saving.`, `Build ulang ${service.serviceID} setelah menyimpan.`) : environmentImpact.changed ? text(`Restart ${service.serviceID} after saving.`, `Mulai ulang ${service.serviceID} setelah menyimpan.`) : text(`No environment changes for ${service.serviceID}.`, `Tidak ada perubahan variabel lingkungan untuk ${service.serviceID}.`)}</p>}
                {environmentReview?.serviceID===service.serviceID && <div className="text-muted"><EnvironmentReview sources={environmentReview.sources} protectedKeys={[...Object.keys(service.secretRefs??{}),...environmentReview.sources.filter(source=>source.source==='Global'||source.source==='Project').flatMap(source=>Object.keys(source.values??{}))]} endpointKeys={endpointKeysForService(endpointDraft, service.role)} authorized={!settingsLocked&&!settingsSaving} onApply={values=>{const nextValues=formatEnvironment(values);const impact=draftEnvironmentImpact({...environmentReview.context,draftService:parseEnvironment(nextValues)});setServiceEnvironments(old=>({...old,[service.serviceID]:{...draft,values:nextValues}}));setEnvironmentImpact({serviceID:service.serviceID,changed:impact.changed||environmentReview.context.endpointChanged,browserBuild:environmentReview.context.browserBuild});setEnvironmentReview(undefined);}} /></div>}
                </fieldset>;
              })}
            </section>}
            {environmentReviewError && <p role="alert" className="text-bad-fg">{environmentReviewError}</p>}
            {project.config?.services?.some(service=>service.docker) && <section className="space-y-3 rounded-xl border border-line bg-surface p-4" aria-label={text("Docker execution review", "Tinjauan eksekusi Docker")}>
              <h3 className="font-semibold">{text("Docker execution review", "Tinjauan eksekusi Docker")}</h3>
              <p className="text-muted">{text("Review again after changing the Compose file, local image, ports, limits, or service variables. Save project settings first.", "Tinjau kembali setelah mengubah berkas Compose, image lokal, port, batas, atau variabel layanan. Simpan pengaturan proyek terlebih dahulu.")}</p>
              {project.config.services.filter(service=>service.docker).map(service=><label key={service.serviceID} className="grid gap-1">
                {text(`${service.serviceID}: Writable host paths (one per line)`, `${service.serviceID}: Jalur host yang dapat ditulis (satu per baris)`)}
                <textarea className="panel-input" rows={2} disabled={settingsLocked||settingsSaving} value={writableHosts[service.serviceID]??service.docker?.writableMountSubpaths?.join('\n')??''} onChange={e=>setWritableHosts({...writableHosts,[service.serviceID]:e.target.value})}/>
              </label>)}
              <p className="text-muted">{text("Use paths relative to each service folder. Leave blank unless a bind mount needs to modify host files.", "Gunakan jalur relatif terhadap folder layanan. Kosongkan kecuali bind mount perlu mengubah berkas host.")}</p>
              <button type="button" className="panel-button" disabled={settingsLocked||settingsSaving||isSettingsDirty} onClick={async()=>{
                setSettingsError(null); setDockerReview(undefined); setSettingsSaving(true);
                try {
                  const rows = await ReviewProjectDocker(project.projectID,project.configRevision);
                  setDockerReview({projectID:project.projectID,revision:project.configRevision,rows});
                } catch (err) { setSettingsError(String(err)); }
                finally { setSettingsSaving(false); }
              }}>{text("Review saved Docker configuration", "Tinjau konfigurasi Docker tersimpan")}</button>
              {currentDockerReview && <div className="space-y-2" aria-live="polite">
                {currentDockerReview.rows.map(row=><div key={row.serviceID}><p>{row.serviceID}</p><p className="break-all font-mono">{row.image}</p><p className="break-all font-mono">{JSON.stringify(row.argv)}</p>
                  {row.volumes?.map(volume=><p key={volume.target} className="break-all text-muted">{text("Named volume", "Volume bernama")} {volume.source} {text("to", "ke")} {volume.target} ({volume.readOnly?text('read-only','hanya-baca'):text('read/write','baca/tulis')})</p>)}
                  {row.bindMounts?.map(mount=><p key={mount.target} className="break-all text-muted">{text("Host path", "Jalur host")} {mount.source} {text("to", "ke")} {mount.target} ({mount.readOnly?text('read-only','hanya-baca'):text('read/write','baca/tulis')})</p>)}
                </div>)}
                {currentDockerReview.rows.some(row=>row.bindMounts?.some(mount=>!mount.readOnly)) && <p className="text-warn">{text("This container can modify or delete files in writable host paths.", "Kontainer ini dapat mengubah atau menghapus berkas pada jalur host yang dapat ditulis.")}</p>}
                <p className="text-muted">{text("Named volume data is preserved on stop and project removal.", "Data volume bernama tetap tersimpan saat dihentikan dan proyek dihapus.")}</p>
                <button type="button" className="panel-button panel-primary" disabled={settingsLocked||settingsSaving||isSettingsDirty} onClick={async()=>{
                  setSettingsError(null); setSettingsSaving(true);
                  try {
                    await SaveProjectDockerReview(project.projectID,currentDockerReview.revision,currentDockerReview.rows);
                    setDockerReview(undefined); onUpdated?.();
                  } catch (err) { setDockerReview(undefined); setSettingsError(String(err)); }
                  finally { setSettingsSaving(false); }
                }}>{text("Approve Docker execution", "Setujui eksekusi Docker")}</button>
              </div>}
            </section>}
            {/* Save Action Bar */}
            <div className="flex flex-wrap items-center justify-between gap-3 p-4 rounded-2xl border border-line bg-surface">
              <div>
                {settingsSuccess && (
                  <span className="flex items-center gap-1.5 text-ok-fg text-xs font-bold">
                    <Check className="h-4 w-4" /> {text("Settings saved", "Pengaturan disimpan")}
                  </span>
                )}
                {settingsError && (
                  <span className="flex items-center gap-1.5 text-bad-fg text-xs font-bold">
                    <AlertTriangle className="h-4 w-4" /> {settingsError}
                  </span>
                )}
              </div>
              <div className="flex flex-wrap gap-2">
                <button
                  type="button"
                  disabled={!isSettingsDirty || settingsSaving || settingsLocked}
                  onClick={handleDiscardSettings}
                  className="rounded-lg border border-line px-4 py-2 text-muted hover:border-line-strong hover:text-fg disabled:opacity-40 cursor-pointer"
                >
                  {text("Discard changes", "Buang perubahan")}
                </button>
                <button
                  type="button"
                  disabled={!isSettingsDirty || settingsSaving || settingsLocked}
                  onClick={handleSaveSettings}
                  className="rounded-lg bg-accent px-5 py-2 font-semibold text-on-accent hover:bg-accent-strong disabled:opacity-40 cursor-pointer"
                >
                  {settingsSaving ? t.saving : t.saveChanges}
                </button>
              </div>
            </div>

            {/* Danger Zone */}
            <div className="rounded-2xl border border-bad/30 bg-surface p-5 space-y-3">
              <h3 className="text-base font-semibold text-bad-fg">{text("Remove project", "Hapus proyek")}</h3>
              <p className="text-xs text-muted">
                {text("Removing this project frees its port and keeps your files.", "Menghapus proyek ini membebaskan port tanpa menghapus berkas Anda.")}
                
              </p>
              {cleanupError && (
                <div className="rounded-lg border border-bad/30 bg-bad/10 p-3 text-xs text-bad-fg" role="alert">
                  {cleanupError}
                </div>
              )}
              {hasOwnedPublishingResources && (
                <div className="border-t border-bad/20 pt-3">
                  <p className="text-xs text-muted">
                    {text("Stop this project before deleting its Cloudflare tunnel or DNS record.", "Hentikan proyek ini sebelum menghapus tunnel Cloudflare atau data DNS-nya.")}
                  </p>
                  <button
                    type="button"
                    onClick={handleCleanupPublishing}
                    disabled={cleanupSaving || isRunning || isStarting || isStopping}
                    className="mt-2 flex items-center gap-1.5 rounded-lg border border-bad/30 bg-bad/10 px-4 py-2 text-bad-fg hover:bg-bad/20 disabled:opacity-40"
                  >
                    <Trash2 className="h-4 w-4" />
                    {cleanupSaving ? text("Deleting…", "Menghapus…") : text("Delete managed Cloudflare resources", "Hapus sumber daya Cloudflare yang dikelola")}
                  </button>
                </div>
              )}
              <div className="pt-2">
                <button
                  type="button"
                  onClick={handleRemoveProject}
                  className="flex items-center gap-1.5 rounded-lg border border-bad/30 bg-bad/10 px-4 py-2 text-bad-fg hover:bg-bad/20 font-bold"
                >
                  <Trash2 className="h-4 w-4" />
                  {t.removeProject}
                </button>
              </div>
            </div>
          </div>
        )}
      </div>

      {/* Frontend Modal */}
      {showFrontendModal && (
        <FrontendConnection
          project={project}
          onClose={() => setShowFrontendModal(false)}
          onUpdated={() => onUpdated?.()}
        />
      )}
    </main>
  );
};

export default ProjectDetail;
