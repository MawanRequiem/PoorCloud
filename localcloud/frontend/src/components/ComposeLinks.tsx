import { useRef, useState } from "react";
import type { projects } from "../../wailsjs/go/models";
import { useLang } from "../i18n";
import type { ProjectState } from "../types";
import { ConfirmModal } from "./ConfirmModal";

export type ComposeLinksProps = Readonly<{
  stack: projects.DockerObject;
  project: ProjectState;
  members: ReadonlyMap<string, projects.DockerObject>;
  busy: boolean;
  onApprove: (
    projectID: string,
    stack: projects.DockerObject,
    startup: boolean,
  ) => Promise<void>;
}>;

type Action = "link" | "startup";
type Eligibility = Readonly<{ action: Action; ids: readonly string[] }>;

const copy = {
  en: {
    link: "Link containers",
    startup: "Start linked containers with project",
    ids: "Container IDs",
    linkTitle: "Link Compose containers?",
    startupTitle: "Start linked containers with project?",
    safety:
      "Link only these containers. This does not start them or transfer ownership. Stopping the project leaves them running.",
    startupSafety:
      "Only these containers will start with the project. They remain external and won’t stop with the project.",
    pending: "Working…",
  },
  id: {
    link: "Tautkan kontainer",
    startup: "Mulai kontainer tertaut bersama proyek",
    ids: "ID kontainer",
    linkTitle: "Tautkan kontainer Compose?",
    startupTitle: "Mulai kontainer tertaut bersama proyek?",
    safety:
      "Hanya tautkan kontainer ini. Kontainer tidak dijalankan atau dipindahkan kepemilikannya. Kontainer tetap berjalan saat proyek dihentikan.",
    startupSafety:
      "Hanya kontainer ini yang dijalankan bersama proyek. Kontainer tetap eksternal dan tidak dihentikan bersama proyek.",
    pending: "Memproses…",
  },
} as const;

function evaluate(
  stack: projects.DockerObject,
  project: ProjectState,
  members: ReadonlyMap<string, projects.DockerObject>,
): Eligibility | undefined {
  const rawIDs = stack.memberIDs;
  if (
    stack.kind !== "compose" ||
    stack.owned ||
    !stack.id ||
    !stack.name ||
    stack.name !== stack.id ||
    !stack.daemon ||
    !project.projectID ||
    !rawIDs?.length ||
    rawIDs.length > 32
  ) {
    return undefined;
  }

  const ids = rawIDs;
  if (
    new Set(ids).size !== ids.length ||
    ids.some((id, index) =>
      !/^[a-f\d]{64}$/.test(id) || (index > 0 && ids[index - 1] >= id),
    )
  ) {
    return undefined;
  }

  const links = project.config?.dockerLinks ?? [];
  const linksByID = new Map(
    links
      .filter((link) => link.daemon === stack.daemon)
      .map((link) => [link.containerID, link]),
  );
  let missing = 0;
  let exclusivelyLinked = true;
  let startupEnabled = true;
  for (const id of ids) {
    const member = members.get(id);
    if (
      !member ||
      member.id !== id ||
      member.daemon !== stack.daemon ||
      member.owned
    ) {
      return undefined;
    }
    const linkedProjectIDs = member.linkedProjectIDs ?? [];
    const distinctProjectIDs = new Set(linkedProjectIDs);
    const link = linksByID.get(id);
    const linked = link !== undefined;
    if (
      linkedProjectIDs.length !== member.linkedProjects ||
      distinctProjectIDs.size !== member.linkedProjects ||
      linkedProjectIDs.includes(project.projectID) !== linked
    ) {
      return undefined;
    }
    if (!linked) missing++;
    if (
      distinctProjectIDs.size !== 1 ||
      !distinctProjectIDs.has(project.projectID)
    ) {
      exclusivelyLinked = false;
    }
    if (!link?.startWithProject) startupEnabled = false;
  }

  if (missing > 0 && links.length + missing <= 32) {
    return { action: "link", ids };
  }
  if (exclusivelyLinked && !startupEnabled) return { action: "startup", ids };
  return undefined;
}

export function ComposeLinks({ stack, project, members, busy, onApprove }: ComposeLinksProps) {
  const { lang } = useLang();
  const text = copy[lang === "id" ? "id" : "en"];
  const eligible = evaluate(stack, project, members);
  if (!eligible) return null;

  const key = JSON.stringify([
    project.projectID,
    project.name,
    stack.daemon,
    stack.id,
    stack.memberIDs,
    eligible.action,
  ]);
  return (
    <Consent
      key={key}
      stack={stack}
      project={project}
      busy={busy}
      onApprove={onApprove}
      action={eligible.action}
      ids={eligible.ids}
      text={text}
    />
  );
}

type ConsentProps = Readonly<{
  stack: projects.DockerObject;
  project: ProjectState;
  busy: boolean;
  onApprove: ComposeLinksProps["onApprove"];
  action: Action;
  ids: readonly string[];
  text: (typeof copy)["en"] | (typeof copy)["id"];
}>;

function Consent({ stack, project, busy, onApprove, action, ids, text }: ConsentProps) {
  const [open, setOpen] = useState(false);
  const [acting, setActing] = useState(false);
  const actingRef = useRef(false);
  const label = action === "startup" ? text.startup : text.link;
  const closeReview = () => {
    if (!actingRef.current) setOpen(false);
  };
  const confirm = async () => {
    if (busy || actingRef.current) return;
    actingRef.current = true;
    setActing(true);
    try {
      await onApprove(project.projectID, stack, action === "startup");
    } finally {
      actingRef.current = false;
      setActing(false);
      setOpen(false);
    }
  };

  return (
    <div className="flex flex-wrap gap-2">
      <button
        type="button"
        className="panel-button"
        disabled={busy || acting}
        onClick={() => setOpen(true)}
      >
        {label}
      </button>
      {open && (
        <ConfirmModal
          open
          title={action === "startup" ? text.startupTitle : text.linkTitle}
          body={`${project.name} (${project.projectID}) · ${stack.daemon} · ${stack.name}\n${action === "startup" ? text.startupSafety : text.safety}`}
          details={{ label: text.ids, value: ids.join("\n") }}
          confirmLabel={acting ? text.pending : label}
          onConfirm={() => void confirm()}
          onClose={closeReview}
        />
      )}
    </div>
  );
}
