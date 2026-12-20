import { ConsoleDock } from "./components/ConsoleDock";
import { useRecovery } from "./lib/useRecovery";
import { canNavigate } from "./lib/useUnsavedNavigation";
import { useState, useEffect, useCallback, useRef, lazy, Suspense } from "react";
import { Sidebar } from "./components/Sidebar";
import { Settings } from "./screens/Settings";
import { AddProjectModal } from "./components/AddProjectModal";
import { Toasts } from "./components/Toast";
import { Dashboard } from "./screens/Dashboard";
const ProjectDetail = lazy(() => import("./screens/ProjectDetail").then(m => ({default:m.ProjectDetail})));
import { ConfirmModal } from "./components/ConfirmModal";
import { OOMModal } from "./components/OOMModal";
import type { ProjectState, ScanResult } from "./types";
import {
  ListProjects,
  StartProject,
  StopProject,
  RemoveProject,
  RegisterAndStartProjectWithConfig,
  InstallCloudflared,
} from "../wailsjs/go/main/App";
import { EventsOn } from "../wailsjs/runtime/runtime";
import { pushToast, dismissToast, type ToastAction } from "./lib/toast";
import { useT } from "./i18n";

// Device-local notification prefs (Settings > Notifications).
const notifyEnabled = (key: string) => localStorage.getItem(key) !== "false";

function isCloudflaredMissing(err?: string): boolean {
  if (!err) return false;
  return /cloudflared (binary )?not found/i.test(err);
}

type AppView = "dashboard" | "project-detail" | "settings";

function App() {
  const t = useT();
  const [projects, setProjects] = useState<ProjectState[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [loadFailed, setLoadFailed] = useState(false);
  const [selectedProjectID, setSelectedProjectID] = useState<string | null>(null);
  const [addProjectOpen, setAddProjectOpen] = useState(false);
  const [logService, setLogService] = useState<string>();
  const [consoleClosed, setConsoleClosed] = useState(false);
  const [currentView, setCurrentView] = useState<AppView>("dashboard");
  const [confirmStopID, setConfirmStopID] = useState<string | null>(null);
  const selectedProject = projects.find((p) => p.projectID === selectedProjectID);
  const [narrow, setNarrow] = useState(() => window.matchMedia('(max-width: 760px)').matches);
  const [pinned, setPinned] = useState(() => localStorage.getItem('lc-sidebar-open') !== 'false');
  const [drawer, setDrawer] = useState(false);
  const sidebarOpen = narrow ? drawer : pinned;
  useEffect(() => {
    const query = window.matchMedia('(max-width: 760px)');
    const change = () => { setNarrow(query.matches); setDrawer(false); };
    query.addEventListener('change', change);
    return () => query.removeEventListener('change', change);
  }, []);
  const toggleSidebar = () => {
    if (narrow) return setDrawer(!drawer);
    localStorage.setItem('lc-sidebar-open', String(!pinned));
    setPinned(!pinned);
  };

  // OOM recovery state: strictly targeted to the affected project & run
  interface OOMRecovery {
    projectID: string;
    runID: string;
    memoryLimit: number;
  }
  const [oomRecovery, setOomRecovery] = useState<OOMRecovery | null>(null);

  useEffect(() => {
    refreshProjects();
  }, []);

  useEffect(() => {
    const unsubTunnel = EventsOn("tunnel-status", (data: { projectID?: string; status: string; url?: string; error?: string }) => {
      if (!notifyEnabled("lc-notify-tunnel")) {
        refreshProjects();
        return;
      }
      if (data.status === "CONNECTED") {
        pushToast("success", t.tunnelReadyToast, data.url ? { detail: data.url } : undefined);
      } else if (data.status === "FAILED") {
        if (isCloudflaredMissing(data.error)) {
          const action: ToastAction = {
            label: t.install,
            run: () => void installCloudflared(),
          };
          pushToast("error", t.tunnelFailedToast, {
            detail: t.installingCf.replace("…", "") + " — " + (data.error || ""),
            action,
            ttlMs: 15000,
          });
        } else {
          pushToast("error", t.tunnelFailedToast, data.error ? { detail: data.error } : undefined);
        }
      }
      refreshProjects();
    });

    const unsubExit = EventsOn("process-exit", (data: { projectID: string; code: number; reason?: string; expected?: boolean }) => {
      if (!data.expected && data.code !== 0 && notifyEnabled("lc-notify-crash")) {
        pushToast("error", t.serverCrashedToast, data.reason ? { detail: data.reason } : undefined);
      }
      refreshProjects();
    });

    const unsubStarted = EventsOn("process-started", (data: { pid: number; port: number }) => {
      if (data?.port) pushToast("success", t.serverStartedToast(data.port));
      refreshProjects();
    });

    const unsubOOM = (data: { projectID?: string; runID?: string; memoryLimit?: number }) => {
      if (data?.projectID) {
        setOomRecovery({
          projectID: data.projectID,
          runID: data.runID || "",
          memoryLimit: data.memoryLimit || 0,
        });
      }
      refreshProjects();
    };
    const unsubOOMListener = EventsOn("process-oom", unsubOOM);
    let refreshTimer: ReturnType<typeof setTimeout> | undefined;
    const scheduleRefresh = () => { if (!refreshTimer) refreshTimer = setTimeout(() => {refreshTimer=undefined; void refreshProjects();}, 150); };
    const stateSubscriptions = ["application-ready", "frontend-status", "server-health", "process-limits", "resource-usage"].map(event => EventsOn(event, scheduleRefresh));

    return () => {
      stateSubscriptions.forEach(unsub => unsub());
      if (refreshTimer) clearTimeout(refreshTimer);
      unsubTunnel();
      unsubExit();
      unsubStarted();
      unsubOOMListener();
    };
  }, [t]);

  const refreshSequence = useRef(0);
  const refreshProjects = async () => {
    const request = ++refreshSequence.current;
    try {
      const list = await ListProjects();
      if (request === refreshSequence.current) {
        setProjects(list || []);
        setLoaded(true);
        setLoadFailed(false);
      }
    } catch {
      if (request === refreshSequence.current) setLoadFailed(true);
    }
  };

  const recovery = useRecovery(projects, loaded, refreshProjects);

  const installCloudflared = async () => {
    const busyId = pushToast("info", t.installingCf, { ttlMs: 0 });
    try {
      await InstallCloudflared();
      dismissToast(busyId);
      pushToast("success", t.cfInstalled);
    } catch (err) {
      dismissToast(busyId);
      pushToast("error", t.cfInstallFail, { detail: String(err) });
    }
  };

  const handleAddProject = () => {
    setDrawer(false);
    setAddProjectOpen(true);
  };

  const handleAddProjectComplete = async (
    scan: ScanResult,
    config: any,
  ): Promise<string | null> => {
    try {
      const pubMode =
        config.publishingMode ||
        (config.tunnelMode === "permanent"
          ? "named"
          : config.tunnelMode === "ephemeral"
          ? "temporary"
          : "off");

      const fullConfig = {
        run: {
          projectPath: scan.projectPath,
          runtime: config.runtime || (scan.hasBun ? "bun" : "node"),
          scriptName: config.scriptName || scan.devCommand || "dev",
          port: config.port || scan.defaultPort || 3000,
          memoryMB: config.memoryMB || 1024,
          cpuCores: config.cpuCores || 2,
        },
        health: {
          path: config.healthPath || "/",
          expectedStatus: config.healthStatus || 200,
          startupSeconds: config.healthStartup || 45,
        },
        publishing: {
          mode: pubMode,
          connectionID: pubMode === "named" ? (config.cfConnectionID || "") : "",
          hostname: pubMode === "named" ? (config.cfDomain || config.hostname || "").trim() : "",
          ownedTunnel: false,
          ownedDNS: false,
        },
        frontend:
          config.vercelSync && config.vercelProject
            ? {
                connectionID: config.vercelConnectionID || "",
                projectID: config.vercelProject.trim(),
                teamID: config.vercelTeam ? config.vercelTeam.trim() : "",
                target: "preview",
                branch: "",
                envKey: config.vercelEnvKey || "NEXT_PUBLIC_API_URL",
                requestMode: "browser",
                origin: "",
                autoSync: false,
              }
            : undefined,
      };

      const id = await RegisterAndStartProjectWithConfig(scan as any, fullConfig as any);
      await refreshProjects();
      return id;
    } catch (err) {
      pushToast("error", t.startFailToast, { detail: String(err) });
      return null;
    }
  };

  const handleStart = async (projectID: string) => {
    try {
      await StartProject(projectID);
      await refreshProjects();
    } catch (err) {
      pushToast("error", t.startFailToast, { detail: String(err) });
    }
  };

  // STOP always asks first so a misclick never kills a live server.
  const handleStopRequest = useCallback((projectID: string) => {
    setConfirmStopID(projectID);
  }, []);

  const handleStop = async (projectID: string) => {
    try {
      await StopProject(projectID);
      await refreshProjects();
    } catch (err) {
      pushToast("error", t.stopFailToast, { detail: String(err) });
    }
  };

  const handleRemove = async (projectID: string) => {
    try {
      await RemoveProject(projectID);
      if (selectedProjectID === projectID) {
        setSelectedProjectID(null);
        setCurrentView("dashboard");
      }
      await refreshProjects();
    } catch (err) {
      pushToast("error", t.removeFailToast, { detail: String(err) });
    }
  };

  const handleSelectProject = (projectID: string, serviceID?: string) => {
    if (!canNavigate()) return;
    setDrawer(false);
    setSelectedProjectID(projectID);
    setLogService(serviceID);
    setCurrentView("project-detail");
  };

  const loading = (
    <div className={`workspace ${sidebarOpen ? 'rail-open' : ''}`} role="status">
      <div className="page-frame space-y-4 text-muted">
        {t.loadingProjects}
        <div className="h-24 rounded-2xl bg-surface motion-safe:animate-pulse" />
        <div className="h-48 rounded-2xl bg-surface motion-safe:animate-pulse" />
      </div>
    </div>
  );
  return (
    <div onKeyDown={e => {if (drawer && e.key === 'Escape') setDrawer(false)}}>
      {drawer && <button tabIndex={-1} aria-label={t.collapseMenu} className="fixed inset-0 z-20 bg-black/50" onClick={toggleSidebar} />}
      <Sidebar
        view={currentView}
        projects={projects}
        selectedProjectID={selectedProjectID}
        open={sidebarOpen}
        onToggle={toggleSidebar}
        onSelectProject={handleSelectProject}
        onAddProject={handleAddProject}
        onOpenSettings={() => {setDrawer(false); if(canNavigate())setCurrentView("settings")}}
        onNavigateDashboard={() => {setDrawer(false); if(canNavigate())setCurrentView("dashboard")}}
      />

      <div inert={drawer} className={`panel-shell workspace ${sidebarOpen ? "rail-open" : ""}`}>
      <div className="panel-scroll">
      {loadFailed && (
        <div role="alert" className={`workspace ${sidebarOpen ? 'rail-open' : ''} !min-h-0 flex flex-wrap items-center gap-3 bg-bad/10 px-6 py-3 text-bad-fg`}>
          {t.loadProjectsError}
          <button className="rounded-lg border border-current px-3 py-2 font-medium" onClick={refreshProjects}>{t.retryLoad}</button>
        </div>
      )}
      {currentView === "settings" && (
        <Settings
          sidebarOpen={sidebarOpen}
          onBack={() => setCurrentView("dashboard")}
          projects={projects}
        />
      )}

      {currentView === "project-detail" && selectedProject && (
        <Suspense fallback={loading}><ProjectDetail
          project={selectedProject}
          sidebarOpen={sidebarOpen}
          onBack={() => setCurrentView("dashboard")}
          onStart={handleStart}
          onStop={handleStopRequest}
          onUpdated={refreshProjects}
          onShowLogs={() => setConsoleClosed(false)}
        /></Suspense>
      )}

      {currentView === "dashboard" && !loaded && !loadFailed && loading}
      {currentView === "dashboard" && loaded && (
        <Dashboard
          recovery={recovery}
          sidebarOpen={sidebarOpen}
          projects={projects}
          onSelectProject={handleSelectProject}
          onStart={handleStart}
          onStop={handleStopRequest}
          onRemove={handleRemove}
          onStopBatch={async ids => { for (const id of ids) await handleStop(id); }}
          onLogs={(id, service) => { handleSelectProject(id, service); setConsoleClosed(false); }}
          onAddProject={handleAddProject}
        />
      )}

      </div>
      <ConsoleDock projects={projects} projectID={currentView === "project-detail" ? selectedProject?.projectID : undefined}
        serviceID={logService} closed={consoleClosed} onServiceChange={setLogService} onToggle={() => setConsoleClosed(prev => !prev)} />
      </div>
      <ConfirmModal
        open={confirmStopID !== null}
        title={t.confirmStopTitle(
          projects.find((p) => p.projectID === confirmStopID)?.name || t.untitled,
        )}
        body={t.confirmStopBody}
        onConfirm={() => {
          if (confirmStopID) handleStop(confirmStopID);
          setConfirmStopID(null);
        }}
        onClose={() => setConfirmStopID(null)}
      />

      <AddProjectModal
        open={addProjectOpen}
        onComplete={handleAddProjectComplete}
        onClose={() => setAddProjectOpen(false)}
        onViewProject={(id) => handleSelectProject(id)}
      />

      <OOMModal
        open={oomRecovery !== null}
        memoryLimit={oomRecovery?.memoryLimit || 0}
        onRestart={() => {
          if (oomRecovery) handleStart(oomRecovery.projectID);
          setOomRecovery(null);
        }}
        onChangeSettings={() => {
          if (oomRecovery) {
            handleSelectProject(oomRecovery.projectID);
          }
          setOomRecovery(null);
        }}
      />

      <Toasts />
    </div>
  );
}

export default App;
