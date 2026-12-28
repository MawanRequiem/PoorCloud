import { useEffect, useMemo, useState, type PointerEvent } from "react";
import { ChevronDown, ChevronUp, Pin } from "lucide-react";
import { ListProjectActivity } from "../../wailsjs/go/main/App";
import type { core } from "../../wailsjs/go/models";
import { useLang } from "../i18n";
import type { ProjectState } from "../types";
import { LogTerminal, type LogScope } from "./LogTerminal";

type ConsoleTab = "logs" | "events" | "deployments";
interface Props {
  projects: ProjectState[];
  projectID?: string;
  serviceID?: string;
  closed: boolean;
  onToggle: () => void;
  onServiceChange: (serviceID?: string) => void;
}
type ActivityRow = { project: string; item: core.Activity };

export function ConsoleDock({ projects, projectID, serviceID, closed, onToggle, onServiceChange }: Props) {
  const { lang, t } = useLang();
  const text = lang === "id" ? (_en: string, id: string) => id : (en: string, _id: string) => en;
  const [height, setHeight] = useState(236);
  const [pinned, setPinned] = useState<{ scope?: LogScope }>();
  const [tab, setTab] = useState<ConsoleTab>("logs");
  const [activities, setActivities] = useState<ActivityRow[]>([]);
  const [failed, setFailed] = useState(false);
  const [activityLoading, setActivityLoading] = useState(false);
  const [operation, setOperation] = useState("");
  const [source, setSource] = useState("");
  const [classification, setClassification] = useState("");
  const pinnedProjectID = pinned?.scope?.projectID;
  const pinAvailable = !pinnedProjectID || projects.some(item => item.projectID === pinnedProjectID);
  const requested = pinned ? (pinAvailable ? pinned.scope : undefined) : projectID ? { projectID, serviceID } : undefined;
  const project = projects.find(item => item.projectID === requested?.projectID);
  const scope = project ? {
    projectID: project.projectID,
    serviceID: project.services?.some(item => item.serviceID === requested?.serviceID) ? requested?.serviceID : undefined,
  } : undefined;
  const scopedProjectID = scope?.projectID;
  const scopedServiceID = scope?.serviceID;
  const projectIDs = useMemo(() => projects.map(item => item.projectID).sort((a, b) => a.localeCompare(b)), [projects]);
  const names = useMemo(() => new Map(projects.map(item => [item.projectID, item.name])), [projects]);
  const currentSource = project?.name ?? text("All projects", "Semua proyek");
  const recordIDs = JSON.stringify(pinned && !pinAvailable ? [] : scopedProjectID ? [scopedProjectID] : projectIDs);
  const size = (nextHeight: number) => setHeight(Math.max(160, Math.min(nextHeight, Math.floor(window.innerHeight * .65))));
  const begin = (event: PointerEvent<HTMLDivElement>) => {
    if (closed || event.button !== 0) return;
    event.preventDefault();
    event.currentTarget.setPointerCapture(event.pointerId);
  };

  useEffect(() => {
    if (!pinAvailable) setPinned(undefined);
  }, [pinAvailable]);

  useEffect(() => {
    setOperation("");
    setSource("");
    setClassification("");
  }, [tab, scopedProjectID, scopedServiceID]);

  useEffect(() => {
    if (closed || tab === "logs") return;
    let active = true;
    setActivityLoading(true);
    setActivities([]);
    setFailed(false);
    const ids: string[] = JSON.parse(recordIDs);
    void Promise.all(ids.map(async id => {
      try {
        const rows = await ListProjectActivity(id, tab);
        return (rows ?? []).map(activity => ({ project: id, item: activity }));
      } catch {
        if (active) setFailed(true);
        return [];
      }
    })).then(results => {
      if (!active) return;
      setActivities(results.flat().sort((a, b) => b.item.timestamp - a.item.timestamp));
      setActivityLoading(false);
    });
    return () => { active = false; };
  }, [closed, tab, recordIDs]);

  const scopedActivities = activities.filter(({ item }) => !scope?.serviceID || item.serviceID === scope.serviceID);
  const sources = [...new Map(scopedActivities.map(({ project: id, item }) => [JSON.stringify([id, item.serviceID ?? ""]), { id, serviceID: item.serviceID ?? "" }])).entries()].sort((a, b) => {
    const captionA = `${names.get(a[1].id) || a[1].id}${a[1].serviceID ? ` / ${a[1].serviceID}` : ""}`;
    const captionB = `${names.get(b[1].id) || b[1].id}${b[1].serviceID ? ` / ${b[1].serviceID}` : ""}`;
    return captionA.localeCompare(captionB) || a[0].localeCompare(b[0]);
  });
  const duplicateNames = new Set(projects.filter(item => projects.filter(other => other.name === item.name).length > 1).map(item => item.name));
  const sourceLabel = (id: string, serviceID: string) => `${names.get(id) || id}${duplicateNames.has(names.get(id) || "") ? ` (${id})` : ""}${serviceID ? ` / ${serviceID}` : ""}`;
  const operations = [...new Set(scopedActivities.flatMap(({ item }) => item.operationID ? [item.operationID] : []))].sort((a, b) => a.localeCompare(b));
  const eventsList = tab === "events";
  const classifications = (eventsList ? [...new Set(scopedActivities.map(({ item }) => item.kind))] : [...new Set(scopedActivities.map(({ item }) => item.status))]).sort((a, b) => a.localeCompare(b));
  const rows = scopedActivities.filter(({ project: id, item }) => (!source || JSON.stringify([id, item.serviceID ?? ""]) === source) && (!operation || item.operationID === operation) && (!classification || (eventsList ? item.kind : item.status) === classification));

  return <section className="panel-console" aria-label={t.terminalTitle} style={closed ? undefined : { height: `min(${height}px, 65dvh)` }}>
    {!closed && <div role="separator" aria-label={text("Resize console", "Ubah ukuran konsol")} aria-orientation="horizontal" aria-valuenow={height} tabIndex={0} className="panel-grip" onPointerDown={begin} onPointerMove={event => { if (event.currentTarget.hasPointerCapture(event.pointerId)) size(window.innerHeight - event.clientY); }} onKeyDown={event => { if (event.key === "ArrowUp" || event.key === "ArrowDown") { event.preventDefault(); size(height + (event.key === "ArrowUp" ? 24 : -24)); } }} />}
    <div className="panel-console-title">
      <button className="panel-button" aria-expanded={!closed} aria-controls="persistent-console" onClick={onToggle}>{closed ? <ChevronUp size={15} /> : <ChevronDown size={15} />}{t.terminalTitle}</button>
      <span className="truncate text-sm text-muted" title={currentSource}>{currentSource}{scope?.serviceID ? ` / ${scope.serviceID}` : ""}</span>
      <button className="panel-icon ml-auto" aria-pressed={!!pinned} aria-label={text("Pin log source", "Sematkan sumber log")} title={text("Pin log source", "Sematkan sumber log")} onClick={() => setPinned(pinned ? undefined : { scope })}><Pin size={15} /></button>
      {!!project?.services?.length && <select className="panel-input" aria-label={text("Log service", "Layanan log")} value={scope?.serviceID ?? ""} onChange={event => { const id = event.target.value || undefined; if (pinned) setPinned({ scope: { projectID: project.projectID, serviceID: id } }); else onServiceChange(id); }}>
        <option value="">{text("All services", "Semua layanan")}</option>
        {project.services.map(item => <option key={item.serviceID} value={item.serviceID}>{item.serviceID} · {item.role}</option>)}
      </select>}
    </div>
    <div className={`min-h-0 flex-1 flex-col ${closed ? "hidden" : "flex"}`} id="persistent-console" hidden={closed}>
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-1" role="tablist" tabIndex={-1} aria-label={text("Console views", "Tampilan konsol")} onKeyDown={event => {
        if (event.key !== "ArrowLeft" && event.key !== "ArrowRight" && event.key !== "Home" && event.key !== "End") return;
        event.preventDefault();
        const order: ConsoleTab[] = ["logs", "events", "deployments"];
        const index = order.indexOf(tab);
        const next = event.key === "Home" ? 0 : event.key === "End" ? 2 : (index + (event.key === "ArrowRight" ? 1 : 2)) % 3;
        setTab(order[next]);
        event.currentTarget.querySelectorAll<HTMLButtonElement>("[role=tab]")[next].focus();
      }}>
        {(["logs", "events", "deployments"] as const).map(item => <button key={item} type="button" role="tab" aria-selected={tab === item} tabIndex={tab === item ? 0 : -1} className={`panel-button ${tab === item ? "border-accent text-accent" : ""}`} onClick={() => setTab(item)}>{text(item === "logs" ? "Logs" : item === "events" ? "Events" : "Deployments", item === "logs" ? "Log" : item === "events" ? "Peristiwa" : "Deployment")}</button>)}
      </div>
      <div className="min-h-0 flex-1" role="tabpanel" aria-label={text(tab === "logs" ? "Logs" : tab === "events" ? "Events" : "Deployments", tab === "logs" ? "Log" : tab === "events" ? "Peristiwa" : "Deployment")}>
        <div className={`h-full ${tab === "logs" ? "" : "hidden"}`} hidden={tab !== "logs"}><LogTerminal key={JSON.stringify(scope ?? null)} scope={scope} projectIDs={projectIDs} names={names} hidden={closed || tab !== "logs"} /></div>
        {tab !== "logs" && <div className="flex h-full min-h-0 flex-col">
          <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-2">
            {!!operations.length && <label className="flex items-center gap-1">{text("Operation", "Operasi")}<select className="panel-input" aria-label={text("Operation", "Operasi")} value={operation} onChange={event => setOperation(event.target.value)}><option value="">{text("All operations", "Semua operasi")}</option>{operations.map(id => <option key={id} value={id}>{id}</option>)}</select></label>}
            {!!sources.length && <label className="flex items-center gap-1">{text("Source", "Sumber")}<select className="panel-input" aria-label={text("Source", "Sumber")} value={source} onChange={event => setSource(event.target.value)}><option value="">{text("All sources", "Semua sumber")}</option>{sources.map(([key, { id, serviceID }]) => <option key={key} value={key}>{sourceLabel(id, serviceID)}</option>)}</select></label>}
            {failed && <span role="alert" className="text-warn-fg">{text("Some project activity could not load.", "Sebagian aktivitas proyek tidak dapat dimuat.")}</span>}
            {!!classifications.length && <label className="flex items-center gap-1">{text(eventsList ? "Event" : "Status", eventsList ? "Peristiwa" : "Status")}<select className="panel-input" aria-label={text(eventsList ? "Event" : "Status", eventsList ? "Peristiwa" : "Status")} value={classification} onChange={event => setClassification(event.target.value)}><option value="">{text(eventsList ? "All events" : "All statuses", eventsList ? "Semua peristiwa" : "Semua status")}</option>{classifications.map(value => <option key={value} value={value}>{value}</option>)}</select></label>}
          </div>
          {activityLoading ? <p role="status" className="p-4 text-muted">{text("Loading activity…", "Memuat aktivitas…")}</p> : <div className="min-h-0 flex-1 overflow-auto p-3" aria-live="polite">{!rows.length ? <p className="text-muted">{text("No matching activity.", "Tidak ada aktivitas yang cocok.")}</p> : <ul className="divide-y divide-line">{rows.map(({ project: id, item }, index) => <li key={`${id}:${item.timestamp}:${item.operationID ?? item.kind}:${index}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2"><time className="shrink-0 text-muted" dateTime={new Date(item.timestamp).toISOString()}>{new Date(item.timestamp).toLocaleString()}</time><span className="font-medium">{names.get(id) || id}</span>{item.serviceID && <span className="text-muted">{item.serviceID}</span>}<span>{item.kind}</span><span className={item.status === "failed" ? "text-bad-fg" : "text-muted"}>{item.status}</span>{item.operationID && <code className="truncate font-mono text-muted" title={item.operationID}>{item.operationID}</code>}</li>)}</ul>}</div>}
        </div>}
      </div>
    </div>
  </section>;
}
