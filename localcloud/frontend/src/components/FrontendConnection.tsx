import { useDialogFocus } from "../lib/useDialogFocus";
import React, { useState, useEffect, useRef } from "react";
import { motion } from "framer-motion";
import { Globe, ArrowRight, Check, AlertTriangle, ExternalLink, X, RefreshCw, Unlink } from "lucide-react";
import type { ProjectState } from "../types";
import type { core, projects, vercel } from "../../wailsjs/go/models";
import { useT } from "../i18n";
import {
  ConnectFrontend,
  DisconnectFrontend,
  SyncFrontendDeployment,
  PrepareVercelDeployment,
  PrepareVercelStaticDeployment,
  DeployFrontend,
  RecoverFrontendDeployment,
  GetProject,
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
  const [preparation, setPreparation] = useState<vercel.DeploymentPreparation | null>(null);
  const reviewGeneration = useRef(0);
  const [outcomeUnknown, setOutcomeUnknown] = useState(false);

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
      if (data.status === "unknown") {
        setOutcomeUnknown(true);
        setPreparation(null);
        setError(data.error || "Deployment outcome is unknown. Reconcile before any retry.");
        setLoading(false);
        onUpdated();
      } else if (data.status === "deployed" || data.readyState === "READY") {
        setDeployResult({
          deploymentID: data.deploymentID,
          deploymentURL: data.deploymentURL,
          status: "READY",
        });
        setLoading(false);
        onUpdated();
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

  const invalidateReview = () => {
    reviewGeneration.current += 1;
    setPreparation(null);
  };

  const handleRequestModeChange = (mode: "browser" | "server") => {
    setRequestMode(mode);
    invalidateReview();
    if (!existing) {
      setEnvKey(mode === "browser" ? "NEXT_PUBLIC_API_URL" : "API_URL");
    }
  };

  const handleReviewDeployment = async () => {
    setError(null);
    invalidateReview();
    const generation = reviewGeneration.current;
    if (!projectID.trim() || !envKey.trim() || !selectedConnectionID) {
      setError("Vercel connection, project ID, and environment variable are required.");
      return;
    }
    if (!endpointReady) {
      setError("Select a healthy public tunnel or external HTTPS backend before review.");
      return;
    }
    if (target === "preview" && !branch.trim()) {
      setError("Choose the Git branch to deploy this preview.");
      return;
    }
    setLoading(true);
    try {
      let connectionID = selectedConnectionID;
      if (connectionID === "__new__") {
        if (!token.trim()) throw new Error("Vercel API Token is required to configure a new connection.");
        const connection = await ConnectProvider("vercel", token.trim(), "secure");
        connectionID = connection.connectionID;
        setSelectedConnectionID(connectionID);
        setToken("");
      }
      const frontendCfg = {
        connectionID, projectID: projectID.trim(), teamID: teamID.trim(),
        target, branch: target === "preview" ? branch.trim() : "", envKey: envKey.trim(),
        requestMode, origin: "", autoSync,
      };
      const matchesFrontendConfig = (saved: typeof existing) => !!saved && Object.entries(frontendCfg).every(([key, value]) => {
        const current = saved[key as keyof typeof saved];
        return value === current || (current === undefined && (value === "" || value === false || value === "browser"));
      });
      const sameLink = matchesFrontendConfig(existing);
      let reviewProject = project;
      if (!sameLink) {
        await ConnectFrontend(project.projectID, frontendCfg as projects.FrontendConfig);
        reviewProject = await GetProject(project.projectID) as ProjectState;
        const saved = reviewProject.config?.frontend;
        if (!matchesFrontendConfig(saved)) {
          throw new Error("Frontend configuration changed during review. Review the current configuration again.");
        }
      }
      const staticDelivery = reviewProject.config?.vercelDelivery?.deliveryMode === "static";
      const result = staticDelivery
        ? await PrepareVercelStaticDeployment(project.projectID, reviewProject.configRevision)
        : await PrepareVercelDeployment(project.projectID, reviewProject.configRevision);
      if (generation !== reviewGeneration.current) return;
      if (result.incompatibilities?.length) throw new Error(result.incompatibilities.join("; "));
      setPreparation(result);
      onUpdated();
    } catch (err: unknown) {
      if (generation === reviewGeneration.current) setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (generation === reviewGeneration.current) setLoading(false);
    }
  };
  const handleApproveDeployment = async () => {
    if (!preparation || outcomeUnknown) return;
    setLoading(true);
    setError(null);
    try {
      const result = await DeployFrontend(project.projectID, preparation.preparationID);
      setPreparation(null);
      setDeployResult({ deploymentID: result.deploymentID, deploymentURL: result.deploymentURL, status: result.status });
      setLoading(["BUILDING", "QUEUED"].includes(result.status));
      onUpdated();
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : String(err);
      let unknown = /unknown|outcome/i.test(message);
      try {
        const current = await GetProject(project.projectID);
        unknown ||= current.deployment?.status === "unknown";
      } catch {
        // Preserve the provider error; no retry is offered unless reconciliation is available.
      }
      setOutcomeUnknown(unknown);
      setPreparation(null);
      setError(message);
      setLoading(false);
      onUpdated();
    }
  };

  const handleReconcile = async () => {
    if (!project.deployment?.operationID) return;
    setLoading(true);
    try {
      const result = await RecoverFrontendDeployment(project.projectID, project.deployment.operationID);
      setOutcomeUnknown(false);
      setError(result.error || null);
      onUpdated();
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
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

      const sameLink = !!existing && Object.entries(frontendCfg).every(([key, value]) => {
        const saved = existing[key as keyof typeof existing];
        return value === saved || (saved === undefined && (value === "" || value === false || value === "browser"));
      });
      if (!sameLink) {
        await ConnectFrontend(project.projectID, frontendCfg as projects.FrontendConfig);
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
        initial={{ opacity: 0 }}
        animate={{ opacity: 1 }}
        transition={{ duration: 0.14 }}
        className="max-h-full w-full max-w-xl overflow-y-auto rounded-2xl border border-line bg-surface p-4 text-sm shadow-xl sm:p-6 [overflow-wrap:anywhere]"
      >
        {/* Header */}
        <div className="flex items-center justify-between border-b border-line pb-4">
          <div className="flex items-center gap-2.5">
            <div className="rounded-lg bg-accent/10 p-2 text-accent">
              <Globe className="h-5 w-5" />
            </div>
            <div>
              <h2 className="text-xl font-semibold tracking-tight text-fg">Vercel frontend</h2>
              <p className="text-[13px] text-muted">
                Link {project.name} to a deployed Vercel application
              </p>
            </div>
          </div>
          <button
            onClick={onClose}
            aria-label={t.close}
            className="grid size-10 shrink-0 place-items-center rounded-lg text-muted hover:bg-raised hover:text-fg"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Notice on Endpoint */}
        <div className="mt-4 rounded-xl border border-line bg-bg/50 p-3 text-xs">
          <div className="space-y-1">
            <span className="text-muted">Backend URL</span>
            <span className="block font-mono text-[13px] text-fg">
              {backendURL || "No public backend endpoint selected"}
            </span>
          </div>
          {project.config?.publishing.mode === "temporary" && (
            <p className="mt-2 flex items-center gap-1 text-xs text-warn-fg">
              <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
              Quick Tunnel URLs change on restart. Test with Preview first.
            </p>
          )}
        </div>

        {error && (
          <div role="alert" className="mt-3 rounded-lg border border-bad/30 bg-bad/10 p-3 text-xs text-bad-fg">
            {error}
          </div>
        )}

        {/* Form fields */}
        <div className="mt-4 space-y-4 text-[13px]">
          <div>
            <label htmlFor="vercel-selectedConnectionID" className="block text-xs font-medium text-muted">
              Vercel Connection <span className="text-bad-fg">*</span>
            </label>
            <select id="vercel-selectedConnectionID"
              value={selectedConnectionID}
                onChange={(e) => { setSelectedConnectionID(e.target.value); setPreparation(null); }}
              className="mt-1.5 h-10 min-w-0 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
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
              <label htmlFor="vercel-token" className="block text-xs font-medium text-muted">
                Vercel API Token <span className="text-bad-fg">*</span>
              </label>
              <input id="vercel-token"
                type="password"
                placeholder="Enter Vercel Access Token"
                value={token}
                onChange={(e) => setToken(e.target.value)}
                className="mt-1.5 h-10 min-w-0 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
              <p className="mt-1 text-xs text-muted">
                Token will be securely stored in your OS keyring.
              </p>
            </div>
          )}

          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label htmlFor="vercel-projectID" className="block text-xs font-medium text-muted">
                Vercel Project ID <span className="text-bad-fg">*</span>
              </label>
              <input id="vercel-projectID"
                type="text"
                placeholder="prj_..."
                value={projectID}
                onChange={(e) => { setProjectID(e.target.value); setPreparation(null); }}
                className="mt-1.5 h-10 min-w-0 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
            </div>
            <div>
              <label htmlFor="vercel-teamID" className="block text-xs font-medium text-muted">
                Team ID (Optional)
              </label>
              <input id="vercel-teamID"
                type="text"
                placeholder="team_..."
                value={teamID}
                onChange={(e) => { setTeamID(e.target.value); setPreparation(null); }}
                className="mt-1.5 h-10 min-w-0 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
            </div>
          </div>

          {/* Request Mode */}
          <div>
            <p id="request-mode" className="text-xs font-medium text-muted">Request origin</p>
            <div role="group" aria-labelledby="request-mode" className="mt-1.5 grid gap-2 sm:grid-cols-2">
              <button
                type="button"
                aria-pressed={requestMode === "browser"}
                onClick={() => handleRequestModeChange("browser")}
                className={`rounded-lg border px-3 py-2 text-left transition-colors ${
                  requestMode === "browser"
                    ? "border-accent bg-accent/10 text-accent font-bold"
                    : "border-line bg-bg text-muted hover:border-line-strong"
                }`}
              >
                <div>Browser (Client)</div>
                <div className="text-xs text-muted">e.g. Next.js Client, Vite, SPA</div>
              </button>
              <button
                type="button"
                aria-pressed={requestMode === "server"}
                onClick={() => handleRequestModeChange("server")}
                className={`rounded-lg border px-3 py-2 text-left transition-colors ${
                  requestMode === "server"
                    ? "border-accent bg-accent/10 text-accent font-bold"
                    : "border-line bg-bg text-muted hover:border-line-strong"
                }`}
              >
                <div>Server Route / Function</div>
                <div className="text-xs text-muted">e.g. SSR, API route</div>
              </button>
            </div>
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label htmlFor="vercel-target" className="block text-xs font-medium text-muted">
                Target Environment
              </label>
              <select id="vercel-target"
                value={target}
                aria-label="Target Environment"
                onChange={(e) => {
                  const next = e.target.value;
                  if (next !== "preview" && next !== "production") return;
                  setTarget(next);
                  setAutoSync(false);
                  setPreparation(null);
                }}
                className="mt-1.5 h-10 min-w-0 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              >
                <option value="preview">Preview (Recommended)</option>
                <option value="production">Production</option>
              </select>
            </div>
            <div>
              <label htmlFor="vercel-envKey" className="block text-xs font-medium text-muted">
                Environment Variable Name
              </label>
              <input id="vercel-envKey"
                type="text"
                value={envKey}
                onChange={(e) => { setEnvKey(e.target.value); setPreparation(null); }}
                className="mt-1.5 h-10 min-w-0 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
            </div>
          </div>

          {target === "preview" && (
            <div>
              <label htmlFor="vercel-branch" className="block text-xs font-medium text-muted">
                Preview Git Branch (Required)
              </label>
              <input id="vercel-branch"
                type="text"
                placeholder="feature/my-preview"
                aria-label="Preview Git branch"
                required
                value={branch}
                onChange={(e) => { setBranch(e.target.value); setPreparation(null); }}
                className="mt-1.5 h-10 min-w-0 w-full rounded-lg border border-line bg-bg px-3 py-2 text-fg focus:border-accent focus:outline-none"
              />
            </div>
          )}
        </div>

        {(supportsAutoSync || existing?.autoSync) && (
          <div className="mt-4 space-y-2 rounded-lg border border-line p-3 text-xs">
            <label className="flex cursor-pointer items-start gap-2">
              <input type="checkbox" className="size-4 shrink-0 accent-accent" checked={autoSync}
                disabled={canResume || !supportsAutoSync && !autoSync}
                onChange={e => { setAutoSync(e.target.checked); invalidateReview(); }} />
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
        {preparation && (
          <section aria-label="Deployment review" className="mt-4 space-y-3 rounded-xl border border-line bg-bg/50 p-3 text-[13px]">
            <h3 className="font-semibold text-fg">Review Vercel deployment</h3>
            <dl className="grid gap-2 sm:grid-cols-2">
              <div><dt className="text-muted">Vercel project</dt><dd>{preparation.providerProjectName} ({preparation.providerProjectId})</dd></div>
              <div><dt className="text-muted">Target</dt><dd>{preparation.target}{preparation.target === "preview" ? ` · ${preparation.branch}` : " · linked production branch"}</dd></div>
              <div><dt className="text-muted">Git source</dt><dd>{preparation.gitSourceSummary || "Static artifact"}</dd></div>
              <div><dt className="text-muted">Backend endpoint</dt><dd className="break-all font-mono">{preparation.publicEndpoint}</dd></div>
              {preparation.deliveryMode === "static" && <div><dt className="text-muted">Static artifact</dt><dd>{preparation.fileCount} files · {preparation.totalBytes} bytes</dd>{preparation.artifactID && <dd className="font-mono">ID: {preparation.artifactID}</dd>}</div>}
              {preparation.envChanges?.map((change, index) => <div key={`${change.key}-${index}`}><dt className="text-muted">Environment change</dt><dd>{change.key}: {change.action} · {change.target}{change.gitBranch ? ` · ${change.gitBranch}` : ""}</dd></div>)}
              {preparation.incompatibilities?.map((item) => <div key={item} className="text-bad-fg">{item}</div>)}
            </dl>
            <div className="flex gap-2">
              <button disabled={loading || !!preparation.incompatibilities?.length} onClick={handleApproveDeployment} className="h-10 rounded-lg bg-accent px-4 font-bold text-on-accent disabled:opacity-50">Approve and deploy</button>
              <button disabled={loading} onClick={() => setPreparation(null)} className="h-10 rounded-lg border border-line px-4 text-muted">Cancel review</button>
            </div>
          </section>
        )}

        {outcomeUnknown && <button disabled={loading} onClick={handleReconcile} className="mt-3 h-10 rounded-lg border border-line px-4 text-fg">Reconcile deployment status</button>}

        {deployResult && (
          <div
            role="status" className={`mt-4 rounded-xl border p-3 text-[13px] ${
              deployResult.status === "READY"
                ? "border-ok/30 bg-ok/10 text-ok-fg"
                : "border-accent/30 bg-accent/10 text-fg"
            }`}
          >
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                {deployResult.status === "READY" ? (
                  <Check className="h-4 w-4 text-ok-fg" />
                ) : (
                  <RefreshCw className="h-4 w-4 motion-safe:animate-spin text-accent" />
                )}
                <div>
                  <span className="font-bold">
                    {deployResult.status === "READY"
                      ? "Deployment Ready"
                      : `Deployment In Progress (${deployResult.status || "BUILDING"})`}
                  </span>
                  {deployResult.deploymentID && (
                    <div className="text-xs font-mono text-muted">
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
              <p className="mt-2 text-xs text-muted">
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
              className="flex items-center gap-1.5 rounded-lg border border-bad/30 bg-bad/10 px-3 h-10 text-[13px] text-bad-fg hover:bg-bad/20"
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
              className="rounded-lg border border-line px-4 py-2 text-[13px] text-muted hover:border-line-strong hover:text-fg"
            >
              Cancel
            </button>
            <button
              onClick={canResume ? handleSaveAndDeploy : handleReviewDeployment}
              disabled={loading || (!endpointReady && !canResume) || outcomeUnknown}
              className="flex items-center gap-1.5 rounded-lg bg-accent px-4 h-10 text-[13px] font-bold text-on-accent hover:bg-accent-strong disabled:opacity-50"
            >
              {loading ? (
                <>
                  <RefreshCw className="h-3.5 w-3.5 motion-safe:animate-spin" />
                  {preparation ? "Preparing review…" : "Updating & Deploying…"}
                </>
              ) : (
                <>
                  {canResume ? "Check deployment" : "Review deployment"}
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
