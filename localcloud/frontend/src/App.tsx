import { useState, useEffect, useCallback } from "react";
import { Sidebar } from "./components/Sidebar";
import { SettingsPanel } from "./components/SettingsPanel";
import { AddProjectModal } from "./components/AddProjectModal";
import { Toasts } from "./components/Toast";
import { Dashboard } from "./screens/Dashboard";
import { ProjectDetail } from "./screens/ProjectDetail";
import { ConfirmModal } from "./components/ConfirmModal";
import { OOMModal } from "./components/OOMModal";
import type { ProjectState, ScanResult, RunConfig } from "./types";
import {
  ListProjects,
  StartProject,
  StopProject,
  RemoveProject,
  RegisterAndStartProject,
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

function App() {
  const t = useT();
  const [projects, setProjects] = useState<ProjectState[]>([]);
  const [selectedProjectID, setSelectedProjectID] = useState<string | null>(null);
  const [addProjectOpen, setAddProjectOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [detailOpen, setDetailOpen] = useState(false);
  const [confirmStopID, setConfirmStopID] = useState<string | null>(null);
  const selectedProject = projects.find((p) => p.projectID === selectedProjectID);
  // Pinned-open by default; the chevron collapses it. Choice persists.
  const [sidebarOpen, setSidebarOpen] = useState<boolean>(
    () => localStorage.getItem("lc-sidebar-open") !== "false",
  );
  const toggleSidebar = () => {
    setSidebarOpen((prev) => {
      localStorage.setItem("lc-sidebar-open", String(!prev));
      return !prev;
    });
  };

  // OOM state
  const [oomOpen, setOomOpen] = useState(false);
  const [oomMemoryLimit, setOomMemoryLimit] = useState(0);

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

    const unsubOOM = EventsOn("process-oom", (data: { memoryLimit: number }) => {
      setOomMemoryLimit(data.memoryLimit || 0);
      setOomOpen(true);
      refreshProjects();
    });

    return () => {
      unsubTunnel();
      unsubExit();
      unsubStarted();
      unsubOOM();
    };
  }, [t]);

  const refreshProjects = async () => {
    try {
      const list = await ListProjects();
      setProjects(list || []);
    } catch {
      // Wails bindings may not be regenerated yet during dev
    }
  };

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
    setSelectedProjectID(null);
    setAddProjectOpen(true);
  };

  const handleAddProjectComplete = async (
    scan: ScanResult,
    config: RunConfig,
  ): Promise<string | null> => {
    try {
      const id = await RegisterAndStartProject(scan as any, config);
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
        setDetailOpen(false);
      }
      await refreshProjects();
    } catch (err) {
      pushToast("error", t.removeFailToast, { detail: String(err) });
    }
  };

  const handleSelectProject = (projectID: string) => {
    if (selectedProjectID === projectID && detailOpen) {
      setDetailOpen(false);
      return;
    }
    setSelectedProjectID(projectID);
    setDetailOpen(true);
  };

  return (
    <>
      <Sidebar
        projects={projects}
        selectedProjectID={selectedProjectID}
        open={sidebarOpen}
        onToggle={toggleSidebar}
        onSelectProject={handleSelectProject}
        onAddProject={handleAddProject}
        onOpenSettings={() => setSettingsOpen(true)}
      />

      {detailOpen && selectedProject && (
        <ProjectDetail
          project={selectedProject}
          sidebarOpen={sidebarOpen}
          onBack={() => setDetailOpen(false)}
          onStart={handleStart}
          onStop={handleStopRequest}
        />
      )}

      {!detailOpen && (
      <Dashboard
        sidebarOpen={sidebarOpen}
        projects={projects}
        onSelectProject={handleSelectProject}
        onStart={handleStart}
        onStop={handleStopRequest}
        onRemove={handleRemove}
        onUpdated={refreshProjects}
        onAddProject={handleAddProject}
      />
      )}

      <ConfirmModal
        open={confirmStopID !== null}
        title={t.confirmStopTitle(selectedProject?.name || t.untitled)}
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
      />

      <SettingsPanel
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
      />

      <OOMModal
        open={oomOpen}
        memoryLimit={oomMemoryLimit}
        onRestart={() => {
          setOomOpen(false);
          if (selectedProjectID) handleStart(selectedProjectID);
        }}
        onChangeSettings={() => {
          setOomOpen(false);
          setSettingsOpen(true);
        }}
      />

      <Toasts />
    </>
  );
}

export default App;
