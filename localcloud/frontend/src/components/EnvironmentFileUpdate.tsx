import { useEffect, useRef, useState } from "react";
import { PickEnvironmentUpdate } from "../../wailsjs/go/main/App";
import { useLang } from "../i18n";

 type Props = Readonly<{ projectID: string; serviceID: string; revision: number; keys: readonly string[]; disabled: boolean }>;
type Result = "success" | "error" | null;

export function EnvironmentFileUpdate({ projectID, serviceID, revision, keys, disabled }: Props) {
  const { lang } = useLang();
  const [selectedKey, setSelectedKey] = useState("");
  const [result, setResult] = useState<Result>(null);
  const [pending, setPending] = useState(false);
  const requestLock = useRef(false);
  const keyContent = JSON.stringify(keys);
  const current = useRef({ projectID, serviceID, revision, keyContent, disabled });
  current.current = { projectID, serviceID, revision, keyContent, disabled };
  const previous = useRef({ projectID, serviceID, revision, keyContent, disabled });

  useEffect(() => {
    const changed = previous.current.projectID !== projectID || previous.current.serviceID !== serviceID || previous.current.revision !== revision || previous.current.keyContent !== keyContent || previous.current.disabled !== disabled;
    previous.current = { projectID, serviceID, revision, keyContent, disabled };
    if (changed) {
      setSelectedKey("");
      setResult(null);
    }
  }, [projectID, serviceID, revision, keyContent, disabled]);

  const text = lang === "id"
    ? { label: "Variabel layanan tersimpan", button: "Perbarui kunci .env yang dipilih…", success: "File lingkungan berhasil diperbarui.", error: "File lingkungan tidak dapat diperbarui." }
    : { label: "Saved service variable", button: "Update selected .env key…", success: "Environment file updated.", error: "Could not update the environment file." };

  const unavailable = disabled || keys.length === 0 || pending;
  const update = async () => {
    if (unavailable || !selectedKey || requestLock.current) return;
    requestLock.current = true;
    setPending(true);
    setResult(null);
    const snapshot = { projectID, serviceID, revision, keyContent, disabled };
    const key = selectedKey;
    const isCurrent = () => {
      const value = current.current;
      return value.projectID === snapshot.projectID && value.serviceID === snapshot.serviceID && value.revision === snapshot.revision && value.keyContent === snapshot.keyContent && value.disabled === snapshot.disabled;
    };
    try {
      const updated = await PickEnvironmentUpdate(projectID, serviceID, key, revision);
      if (isCurrent() && updated) setResult("success");
    } catch {
      if (isCurrent()) setResult("error");
    } finally {
      requestLock.current = false;
      setPending(false);
    }
  };

  return (
    <div className="flex flex-wrap items-end gap-2">
      <label className="grid gap-1">
        <span>{text.label}</span>
        <select className="panel-input" value={selectedKey} disabled={disabled || keys.length === 0 || pending} onChange={event => { setSelectedKey(event.target.value); setResult(null); }}>
          <option value=""></option>
          {keys.map(key => <option key={key} value={key}>{key}</option>)}
        </select>
      </label>
      <button type="button" className="panel-button" disabled={unavailable || !selectedKey} onClick={update}>{text.button}</button>
      {result === "success" && <output className="text-sm text-ok-fg">{text.success}</output>}
      {result === "error" && <p role="alert" className="text-sm text-bad-fg">{text.error}</p>}
    </div>
  );
}
