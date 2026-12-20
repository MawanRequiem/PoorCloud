import { useEffect, useState } from "react";
import { CancelOperation, GetOperation, PublishApplicationOperation, StopPublishing } from "../../wailsjs/go/main/App";
import type { ProjectState } from "../types";

export function PublicationControls({ project, onUpdated }: { project: ProjectState; onUpdated?: () => void }) {
  const storageKey = `poorcloud.publication.${project.projectID}`;
  const [operationID, setOperationID] = useState(() => sessionStorage.getItem(storageKey) || "");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const mode = project.config?.publishing?.mode;
  const active = ["connected", "connecting", "reconnecting"].includes(project.publishingStatus || "");
  const target = project.config?.publishing?.target === "api" ? "API" : "website";
  const staticWebsiteNeedsPreview = target === "website" && project.config?.services?.some(service => service.previewKind === "static") && project.processStatus !== "running";

  useEffect(() => {
    setOperationID(sessionStorage.getItem(storageKey) || "");
    setError("");
    setMessage("");
  }, [storageKey]);

  useEffect(() => {
    if (!operationID) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const operation = await GetOperation(operationID);
        if (disposed) return;
        if (operation.projectID !== project.projectID) throw new Error("Publication operation belongs to another project.");
        if (operation.status === "running") {
          setMessage(operation.phase === "starting" ? "Starting required services…" : "Checking public reachability…");
          timer = setTimeout(poll, 500);
          return;
        }
        sessionStorage.removeItem(storageKey);
        setOperationID("");
        setMessage(operation.status === "succeeded" ? "Publication is ready." : "");
        if (operation.status !== "succeeded") setError(operation.message || "Publication did not complete.");
        onUpdated?.();
      } catch (err) {
        if (disposed) return;
        sessionStorage.removeItem(storageKey);
        setOperationID("");
        setError(String(err));
      }
    };
    void poll();
    return () => { disposed = true; clearTimeout(timer); };
  }, [operationID, project.projectID, storageKey, onUpdated]);

  const publish = async () => {
    setBusy(true);
    setError("");
    setMessage("");
    try {
      const operation = await PublishApplicationOperation(project.projectID, project.configRevision);
      sessionStorage.setItem(storageKey, operation.id);
      setOperationID(operation.id);
      onUpdated?.();
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };
  const stop = async () => {
    setBusy(true);
    setError("");
    try {
      if (operationID) await CancelOperation(operationID);
      else await StopPublishing(project.projectID);
      setMessage(operationID ? "Canceling publication…" : "Publication stopped. Local services remain available.");
      onUpdated?.();
    } catch (err) { setError(String(err)); }
    finally { setBusy(false); }
  };

  if (!mode || mode === "off") return null;
  return <section aria-label="Publication" className="mx-6 my-4 rounded-lg border border-line p-4">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 className="text-sm font-semibold text-fg">Public {target}</h2>
        <p className="mt-1 text-xs text-muted">{target === "API" ? "Publishes the configured backend API. Required services start first." : "Publishes the configured website and its configured API routes."}</p>
        <p className="mt-1 text-xs text-muted">Stopping publication keeps local services running. Canceling initial startup stops that new application run.</p>
        {staticWebsiteNeedsPreview && <p className="mt-1 text-xs text-muted">Build and preview the static website before publishing it.</p>}
      </div>
      {operationID || active ?
        <button disabled={busy} onClick={() => void stop()} className="rounded-lg border border-line px-3 py-2 text-sm disabled:opacity-50">{operationID ? "Cancel publication" : "Stop publishing"}</button> :
        <button disabled={busy || staticWebsiteNeedsPreview || project.processStatus === "starting" || project.processStatus === "stopping"} onClick={() => void publish()} className="rounded-lg border border-line px-3 py-2 text-sm disabled:opacity-50">{busy ? "Starting…" : `Publish ${target}`}</button>}
    </div>
    {message && <p role="status" className="mt-2 text-xs text-muted">{message}</p>}
    {error && <p role="alert" className="mt-2 text-xs text-bad-fg">{error}</p>}
  </section>;
}
