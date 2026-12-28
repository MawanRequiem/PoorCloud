import { Globe } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { CancelOperation, GetOperation, PublishApplicationOperation, StopPublishing } from "../../wailsjs/go/main/App";
import type { ProjectState } from "../types";
import { useT } from "../i18n";

export function PublicationControls({ project, onUpdated }: { project: ProjectState; onUpdated?: () => void }) {
  const storageKey = `poorcloud.publication.${project.projectID}`;
  const t = useT();
  const translations = useRef(t);
  translations.current = t;
  const [operationID, setOperationID] = useState(() => sessionStorage.getItem(storageKey) || "");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const mode = project.config?.publishing?.mode;
  const active = ["connected", "connecting", "reconnecting"].includes(project.publishingStatus || "");
  const isAPI = project.config?.publishing?.target === "api";
const target = isAPI ? t.publicationAPI : t.publicationWebsite;
const staticWebsiteNeedsPreview = !isAPI && project.config?.services?.some(service => service.previewKind === "static") && project.processStatus !== "running";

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
           setMessage(operation.phase === "starting" ? translations.current.publicationStartingServices : translations.current.publicationCheckingReachability);
          timer = setTimeout(poll, 500);
          return;
        }
        sessionStorage.removeItem(storageKey);
        setOperationID("");
         setMessage(operation.status === "succeeded" ? translations.current.publicationReady : "");
         if (operation.status !== "succeeded") setError(operation.message || translations.current.publicationIncomplete);
        onUpdated?.();
      } catch (err) {
        if (disposed) return;
        sessionStorage.removeItem(storageKey);
        setOperationID("");
        setError(`${translations.current.publicationStatusFailed} ${String(err)}`);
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
    } catch (err) { setError(`${t.publicationActionFailed} ${String(err)}`); }
    finally { setBusy(false); }
  };
  const stop = async () => {
    setBusy(true);
    setError("");
    try {
      if (operationID) await CancelOperation(operationID);
      else await StopPublishing(project.projectID);
       setMessage(operationID ? t.publicationCanceling : t.publicationStopped);
      onUpdated?.();
    } catch (err) { setError(`${t.publicationActionFailed} ${String(err)}`); }
    finally { setBusy(false); }
  };

  if (!mode || mode === "off") return null;
   return <section aria-label={t.publicationLabel} className="py-4 [overflow-wrap:anywhere]">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="relative min-w-0 flex-1 basis-60 pl-7">
        <Globe className="absolute left-0 top-0.5 size-4 text-muted" aria-hidden />
         <h2 className="text-sm font-semibold text-fg">{t.publicationTarget(target)} <span className="ml-1 text-xs font-normal text-muted">{mode === "temporary" ? t.publicationQuickTunnel : t.publicationNamedTunnel}</span></h2>
        <p className="mt-1 text-[13px] text-muted">
           {operationID ? t.publicationCancelStartupHint
            : active ? t.publicationStopTunnelHint
            : isAPI ? t.publicationStartAPIHint
            : t.publicationStartWebsiteHint}
        </p>
         {staticWebsiteNeedsPreview && <p className="mt-1 text-xs text-muted">{t.publicationStaticPreviewHint}</p>}
      </div>
      {operationID || active ?
        <button type="button" disabled={busy} onClick={() => void stop()} className="h-10 rounded-lg border border-line bg-raised px-3 text-[13px] font-medium hover:border-line-strong hover:text-bad-fg disabled:opacity-50">{operationID ? t.publicationCancel : t.publicationStop}</button> :
        <button type="button" disabled={busy || staticWebsiteNeedsPreview || project.processStatus === "starting" || project.processStatus === "stopping"} onClick={() => void publish()} className="h-10 rounded-lg bg-accent px-4 text-[13px] font-semibold text-on-accent hover:bg-accent-strong disabled:opacity-50">{busy ? t.publicationStarting : t.publicationPublish(target)}</button>}
    </div>
    {message && <p role="status" className="mt-2 text-xs text-muted">{message}</p>}
    {error && <p role="alert" className="mt-2 text-xs text-bad-fg">{error}</p>}
  </section>;
}
