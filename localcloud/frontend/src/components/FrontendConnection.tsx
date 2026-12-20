import { useDialogFocus } from "../lib/useDialogFocus";
import React, { useState, useEffect, useRef } from "react";
import { motion } from "framer-motion";
import { Globe, ArrowRight, Check, AlertTriangle, ExternalLink, X, RefreshCw, Unlink } from "lucide-react";
import type { ProjectState } from "../types";
import type { core } from "../../wailsjs/go/models";
import { useT } from "../i18n";
import {
  ConnectFrontend,
  DisconnectFrontend,
  SyncFrontendDeployment,
  ConnectProvider,
  ListConnections,
} from "../../wailsjs/go/main/App";
import { EventsOn } from "../../wailsjs/runtime/runtime";

interface FrontendConnectionProps {
  project: ProjectState;
  onClose: () => void;
  onUpdated: () => void;
}

export const FrontendConnection: React.FC<FrontendConnectionProps> = ({
  project,
  onClose,
  onUpdated,
}) => {
  const t = useT();
  const dialogRef = useRef<HTMLDivElement>(null);
  useDialogFocus(dialogRef,onClose);
  const existing = project.config?.frontend;
  const canResume = !!project.deployment?.deploymentID && ["syncing", "unknown"].includes(project.deployment?.status || "");
  const endpointMode = project.config?.backendEndpoint?.mode;
  const backendURL = endpointMode === "external" ? project.config?.backendEndpoint?.endpointURL || "" : project.backendEndpointURL || project.tunnelURL;
  const endpointReady = endpointMode !== "local" && (endpointMode === "external" ? !!backendURL : project.healthStatus === "healthy" && project.tunnelStatus === "CONNECTED" && project.publishingStatus === "connected" && !!backendURL);


  const [vercelConnections, setVercelConnections] = useState<core.ProviderConnection[]>([]);
  const [selectedConnectionID, setSelectedConnectionID] = useState<string>(
    existing?.connectionID || ""
  );
  const [token, setToken] = useState("");
  const [projectID, setProjectID] = useState(existing?.projectID || "");
  const [teamID, setTeamID] = useState(existing?.teamID || "");
  const [target, setTarget] = useState<"preview" | "production">(
    (existing?.target as "preview" | "production") || "preview"
  );
  const supportsAutoSync = project.config?.publishing.mode === "temporary" && (!endpointMode || endpointMode === "tunnel") && project.config?.vercelDelivery?.deliveryMode !== "static";
  const [autoSync, setAutoSync] = useState(existing?.autoSync ?? false);
  const [branch, setBranch] = useState(existing?.branch || "");
  const [requestMode, setRequestMode] = useState<"browser" | "server">(
    (existing?.requestMode as "browser" | "server") || "browser"
  );
  const [envKey, setEnvKey] = useState(
    existing?.envKey || (requestMode === "browser" ? "NEXT_PUBLIC_API_URL" : "API_URL")
  );

  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(project.deployment?.error || null);
  const [deployResult, setDeployResult] = useState<{
    deploymentID?: string;
    deploymentURL?: string;
    status?: string;
  } | null>(null);

  // Load available connections
  useEffect(() => {
    ListConnections()
      .then((conns) => {
        const vConns = (conns || []).filter((c) => c.provider === "vercel");
        setVercelConnections(vConns);
        if (existing?.connectionID) {
          setSelectedConnectionID(existing.connectionID);
        } else if (vConns.length > 0) {
          setSelectedConnectionID(vConns[0].connectionID);
        } else {
          setSelectedConnectionID("__new__");
        }
      })
      .catch(() => {
        setSelectedConnectionID("__new__");
      });
  }, [existing?.connectionID]);

  // Listen for background frontend-status events
  useEffect(() => {
    const unsub = EventsOn("frontend-status", (data: {
      projectID: string;
      status: string;
      deploymentID?: string;
      deploymentURL?: string;
      readyState?: string;
      error?: string;
    }) => {
      if (data.projectID !== project.projectID) return;
      if (data.status === "deployed" || data.readyState === "READY") {
        setDeployResult({
          deploymentID: data.deploymentID,
          deploymentURL: data.deploymentURL,
          status: "READY",
        });
        setLoading(false);
        onUpdated();
      } else if (data.status === "unknown") {
        setError(data.error || "Deployment status is unknown. Check again to resume.");
        setLoading(false); onUpdated();
      } else if (data.status === "failed" || data.readyState === "ERROR" || data.readyState === "CANCELED") {
        setError(data.error || `Deployment failed with status: ${data.readyState || data.status}`);
        setLoading(false);
        onUpdated();
      } else if (data.status === "syncing" || data.readyState === "BUILDING" || data.readyState === "QUEUED") {
        setDeployResult((prev) => ({
          deploymentID: data.deploymentID || prev?.deploymentID,
          deploymentURL: data.deploymentURL || prev?.deploymentURL,
          status: data.readyState || "BUILDING",
        }));
      }
    });

    return () => {
      if (typeof unsub === "function") unsub();
    };
  }, [project.projectID, onUpdated]);

  const handleRequestModeChange = (mode: "browser" | "server") => {
    setRequestMode(mode);
    if (!existing) {
      setEnvKey(mode === "browser" ? "NEXT_PUBLIC_API_URL" : "API_URL");
    }
  };

  const handleSaveAndDeploy = async () => {
    setError(null);
    if (!projectID.trim()) {
      setError("Vercel Project ID is required");
      return;
    }
    if (!envKey.trim()) {
      setError("Environment variable key is required");
      return;
    }
    if (!endpointReady && !canResume) {
      setError("Select a public tunnel or external HTTPS backend. A local-only backend cannot be used by Vercel.");
      return;
    }

    if (!canResume && target === "preview" && !branch.trim()) {
      setError("Choose the Git branch to deploy this preview.");
      return;
    }

    setLoading(true);
    try {
      let connectionID = selectedConnectionID;
      if (selectedConnectionID === "__new__") {
        if (!token.trim()) {
          setError("Vercel API Token is required to configure a new connection.");
          setLoading(false);
          return;
        }
        const conn = await ConnectProvider("vercel", token.trim(), "secure");
        connectionID = conn.connectionID;
        setSelectedConnectionID(connectionID);
        setToken(""); // Clear secret immediately from memory
      }

      if (!connectionID) {
        setError("Please select or create a valid Vercel connection.");
        setLoading(false);
        return;
      }

      const frontendCfg = {
        connectionID,
        projectID: projectID.trim(),
        teamID: teamID.trim(),
        target,
        branch: target === "preview" ? branch.trim() : "",
        envKey: envKey.trim(),
        requestMode,
        origin: "",
        autoSync,
      };

      const sameLink = existing && Object.entries(frontendCfg).every(([key,value]) => value === (existing as any)[key]);
      if (!sameLink) {
        await ConnectFrontend(project.projectID, frontendCfg as any);
        onUpdated();
      }

      const res = await SyncFrontendDeployment(project.projectID);
      setDeployResult({
        deploymentID: res.deploymentID,
        deploymentURL: res.deploymentURL,
        status: res.status,
      });

      if (["READY", "ERROR", "CANCELED"].includes(res.status)) {
        setLoading(false);
      }
      onUpdated();
    } catch (err: any) {
      setError(err?.message || String(err));
      setLoading(false);
    }
  };

  const disableAutoSync = async () => {
    if (!existing) return;
    setLoading(true);
    try {
      await ConnectFrontend(project.projectID, { ...existing, autoSync: false } as typeof existing);
      onUpdated();
      onClose();
    } catch (err) {
      setError(String(err));
    } finally {
      setLoading(false);
    }
  };

  const handleDisconnect = async () => {
    if (!confirm("Are you sure you want to disconnect this Vercel frontend?")) return;
    setLoading(true);
    try {
      await DisconnectFrontend(project.projectID);
      onUpdated();
      onClose();
    } catch (err: any) {
      setError(err?.message || String(err));
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4">
      <motion.div
        ref={dialogRef} role="dialog" aria-modal="true" aria-label="Connect Vercel frontend"
        initial={{ opacity: 0, scale: 0.95 }}
        animate={{ opacity: 1, scale: 1 }}
        exit={{ opacity: 0, scale: 0.95 }}
        className="max-h-full w-full max-w-xl overflow-y-auto rounded-lg border border-line bg-surface p-6 [overflow-wrap:anywhere]"
      >
        {/* Header */}
        <div className="flex items-center justify-between border-b border-line pb-4">
          <div className="flex items-center gap-2.5">
            <div className="rounded-lg bg-accent/10 p-2 text-accent">
              <Globe className="h-5 w-5" />
            </div>
            <div>
              <h2 className="text-base font-bold text-fg">Connect Vercel Frontend</h2>
              <p className="font-mono text-xs text-muted">
                Link {project.name} to a deployed Vercel application
              </p>
            </div>
          </div>
          <button
            onClick={onClose}
            aria-label={t.close}
            className="rounded-lg p-1.5 text-muted hover:bg-surface-elevated hover:text-fg"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Notice on Endpoint */}
        <div className="mt-4 rounded-xl border border-line bg-bg/50 p-3 text-xs">
          <div className="flex items-center justify-between font-mono">
            <span className="text-muted">Local Backend Endpoint:</span>
            <span className="font-semibold text-fg">
              {backendURL || "No public backend endpoint selected"}
            </span>
          </div>
          {project.config?.publishing.mode === "temporary" && (
            <p className="mt-2 flex items-center gap-1 text-[11px] text-warn-fg">
              <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
              Temporary URL mode: this address changes on each launch. Recommended: Preview deployment.
            </p>
          )}
        </div>

        {error && (
          <div className="mt-3 rounded-lg border border-bad/30 bg-bad/10 p-3 text-xs text-bad-fg">
            {error}
          </div>
        )}

        {/* Form fields */}
        <div className="mt-4 space-y-3 font-mono text-xs">
          <div>
            <label className="block text-[11px] font-bold text-muted uppercase">
              Vercel Connection <span className="text-bad-fg">*</span>
            </label>
            <select
              value={selectedConnectionID}
              onChange={(e) => setSelectedConnectionID(e.target.value)}
              className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
            >
              {vercelConnections.map((c) => (
                <option key={c.connectionID} value={c.connectionID}>
                  {c.displayName ? `${c.displayName} (${c.connectionID})` : c.connectionID}
                </option>
              ))}
              <option value="__new__">+ Add new Vercel token...</option>
            </select>
          </div>

          {selectedConnectionID === "__new__" && (
            <div>
              <label className="block text-[11px] font-bold text-muted uppercase">
                Vercel API Token <span className="text-bad-fg">*</span>
              </label>
              <input
                type="password"
                placeholder="Enter Vercel Access Token"
                value={token}
                onChange={(e) => setToken(e.target.value)}
                className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
              <p className="mt-1 text-[10px] text-muted">
                Token will be securely stored in your OS keyring.
              </p>
            </div>
          )}

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-[11px] font-bold text-muted uppercase">
                Vercel Project ID <span className="text-bad-fg">*</span>
              </label>
              <input
                type="text"
                placeholder="prj_..."
                value={projectID}
                onChange={(e) => setProjectID(e.target.value)}
                className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
            </div>
            <div>
              <label className="block text-[11px] font-bold text-muted uppercase">
                Team ID (Optional)
              </label>
              <input
                type="text"
                placeholder="team_..."
                value={teamID}
                onChange={(e) => setTeamID(e.target.value)}
                className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
            </div>
          </div>

          {/* Request Mode */}
          <div>
            <label className="block text-[11px] font-bold text-muted uppercase">
              Request Origin & Framework Key
            </label>
            <div className="mt-1 grid grid-cols-2 gap-2">
              <button
                type="button"
                onClick={() => handleRequestModeChange("browser")}
                className={`rounded-lg border px-3 py-2 text-left transition-colors ${
                  requestMode === "browser"
                    ? "border-accent bg-accent/10 text-accent font-bold"
                    : "border-line bg-bg text-muted hover:border-line-strong"
                }`}
              >
                <div>Browser (Client)</div>
                <div className="text-[10px] text-faint">e.g. Next.js Client, Vite, SPA</div>
              </button>
              <button
                type="button"
                onClick={() => handleRequestModeChange("server")}
                className={`rounded-lg border px-3 py-2 text-left transition-colors ${
                  requestMode === "server"
                    ? "border-accent bg-accent/10 text-accent font-bold"
                    : "border-line bg-bg text-muted hover:border-line-strong"
                }`}
              >
                <div>Server Route / Function</div>
                <div className="text-[10px] text-faint">e.g. SSR, API route</div>
              </button>
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-[11px] font-bold text-muted uppercase">
                Target Environment
              </label>
              <select
                value={target}
                aria-label="Target Environment"
                onChange={(e) => {
                  setTarget(e.target.value as "preview" | "production");
                  setAutoSync(false);
                }}
                className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              >
                <option value="preview">Preview (Recommended)</option>
                <option value="production">Production</option>
              </select>
            </div>
            <div>
              <label className="block text-[11px] font-bold text-muted uppercase">
                Environment Variable Name
              </label>
              <input
                type="text"
                value={envKey}
                onChange={(e) => setEnvKey(e.target.value)}
                className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
            </div>
          </div>

          {target === "preview" && (
            <div>
              <label className="block text-[11px] font-bold text-muted uppercase">
                Preview Git Branch (Required)
              </label>
              <input
                type="text"
                placeholder="feature/my-preview"
                aria-label="Preview Git branch"
                required
                value={branch}
                onChange={(e) => setBranch(e.target.value)}
                className="mt-1 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
            </div>
          )}
        </div>

        {(supportsAutoSync || existing?.autoSync) && (
          <div className="mt-4 space-y-2 rounded-lg border border-line p-3 text-xs">
            <label className="flex cursor-pointer items-start gap-2">
              <input type="checkbox" className="size-4 shrink-0 accent-accent" checked={autoSync}
                disabled={loading || canResume || !supportsAutoSync && !autoSync}
                onChange={e => setAutoSync(e.target.checked)} />
              {t.autoDeploy}
            </label>
            {target === "production" && <p className="text-warn-fg">{t.productionWarning}</p>}
            {existing?.autoSync && !autoSync && (
              <button disabled={loading} onClick={disableAutoSync} className="py-1 text-left font-semibold underline">
                {t.disableAutoDeploy}
              </button>
            )}
          </div>
        )}

        {/* Progress & Result */}
        {deployResult && (
          <div
            className={`mt-4 rounded-xl border p-3 text-xs ${
              deployResult.status === "READY"
                ? "border-ok/30 bg-ok/10 text-ok-fg"
                : "border-accent/30 bg-accent/10 text-fg"
            }`}
          >
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                {deployResult.status === "READY" ? (
                  <Check className="h-4 w-4 text-ok-fg" />
                ) : (
                  <RefreshCw className="h-4 w-4 animate-spin text-accent" />
                )}
                <div>
                  <span className="font-bold">
                    {deployResult.status === "READY"
                      ? "Deployment Ready"
                      : `Deployment In Progress (${deployResult.status || "BUILDING"})`}
                  </span>
                  {deployResult.deploymentID && (
                    <div className="text-[10px] font-mono text-muted">
                      ID: {deployResult.deploymentID}
                    </div>
                  )}
                </div>
              </div>
              {deployResult.deploymentURL && (
                <a
                  href={`https://${deployResult.deploymentURL}`}
                  target="_blank"
                  rel="noreferrer"
                  className="flex items-center gap-1 font-mono text-fg hover:text-accent hover:underline"
                >
                  {deployResult.deploymentURL}
                  <ExternalLink className="h-3 w-3" />
                </a>
              )}
            </div>
            {deployResult.status !== "READY" && (
              <p className="mt-2 text-[11px] text-muted">
                Environment variable updated to backend URL. Waiting for Vercel build to complete...
              </p>
            )}
          </div>
        )}

        {/* Footer Actions */}
        <div className="mt-6 flex flex-wrap items-center justify-between gap-2 border-t border-line pt-4">
          {existing ? (
            <button
              onClick={handleDisconnect}
              disabled={loading}
              className="flex items-center gap-1.5 rounded-lg border border-bad/30 bg-bad/10 px-3 py-2 font-mono text-xs text-bad-fg hover:bg-bad/20"
            >
              <Unlink className="h-3.5 w-3.5" />
              Disconnect
            </button>
          ) : (
            <div />
          )}

          <div className="flex flex-wrap gap-2">
            <button
              onClick={onClose}
              className="rounded-lg border border-line px-4 py-2 font-mono text-xs text-muted hover:border-line-strong hover:text-fg"
            >
              Cancel
            </button>
            <button
              onClick={handleSaveAndDeploy}
              disabled={loading || (!endpointReady && !canResume)}
              className="flex items-center gap-1.5 rounded-lg bg-accent px-4 py-2 font-mono text-xs font-bold text-white hover:bg-accent-strong disabled:opacity-50"
            >
              {loading ? (
                <>
                  <RefreshCw className="h-3.5 w-3.5 animate-spin" />
                  Updating & Deploying…
                </>
              ) : (
                <>
                  {canResume ? "Check deployment" : "Update URL & Deploy"}
                  <ArrowRight className="h-3.5 w-3.5" />
                </>
              )}
            </button>
          </div>
        </div>
      </motion.div>
    </div>
  );
};
