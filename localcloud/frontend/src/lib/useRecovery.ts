import { useEffect, useRef, useState } from 'react';
import { BringOnline, CancelRecovery, ConsumeLoginLaunch, LoadConfig, LoginEnabled, RecoverProjects, SaveConfig, SetLoginEnabled } from '../../wailsjs/go/main/App';
import { core } from '../../wailsjs/go/models';
import { EventsOn } from '../../wailsjs/runtime/runtime';
import type { ProjectState } from '../types';
import { useLang } from '../i18n';

const selectionKey = 'lc-recovery-projects';
type Feedback = { message: string; error: boolean };

function savedSelection(): string[] {
  try {
    const ids: unknown = JSON.parse(localStorage.getItem(selectionKey) ?? '[]');
    return Array.isArray(ids) ? [...new Set(ids.filter(id => typeof id === 'string'))] : [];
  } catch {
    return [];
  }
}

export function useRecovery(projects: ProjectState[], loaded: boolean, refresh: () => void) {
  const {lang} = useLang();
  const [selected, setSelected] = useState(savedSelection);
  const [feedback, setFeedback] = useState<Record<string, Feedback>>({});
  const [busy, setBusy] = useState(false);
  const [unattended, setUnattended] = useState(false);
  const [settings, setSettings] = useState<core.RecoveryConfig>();
  const [settingsBusy, setSettingsBusy] = useState(false);
  const [login, setLogin] = useState<boolean>();
  const [error, setError] = useState('');
  const checkedLogin = useRef(false);

  useEffect(() => EventsOn('recovery-status', ({ projectID, message, error }: Feedback & { projectID: string }) => {
    setFeedback(prev => ({ ...prev, [projectID]: { message, error } }));
  }), []);

  async function start(ids: string[], unattended = false) {
    if (!unattended && !ids.length) return;
    setError('');
    setBusy(true);
    setUnattended(unattended);
    setFeedback(prev => Object.fromEntries(Object.entries(prev).filter(([id]) => !ids.includes(id))));
    try {
      const results = await (unattended ? RecoverProjects() : BringOnline(ids));
      setFeedback(prev => {
        const next = { ...prev };
        for (const [id, message] of Object.entries(results ?? {})) {
          if (message) next[id] = { message, error: true };
          else if (unattended) next[id] = { message: lang === 'id' ? 'Siap' : 'Ready', error: false };
          else next[id] ??= { message: '', error: false };
        }
        return next;
      });
      refresh();
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
      setUnattended(false);
    }
  }

  useEffect(() => {
    if (!loaded) return;
    const current = new Set(projects.map(p => p.projectID));
    const ids = selected.filter(id => current.has(id));
    if (ids.length !== selected.length) setSelected(ids);
    if (checkedLogin.current) return;
    checkedLogin.current = true;
    LoginEnabled().then(setLogin).catch(err => setError(String(err)));
    LoadConfig().then(config => setSettings(config?.recovery ?? core.RecoveryConfig.createFrom({projects: [], delaySeconds: 0}))).catch(err => setError(String(err)));
    ConsumeLoginLaunch().then(launch => {
      if (launch) return start([], true);
    }).catch(err => setError(String(err)));
  }, [loaded, projects, selected]);

  useEffect(() => {
    if (!loaded) return;
    try {
      localStorage.setItem(selectionKey, JSON.stringify(selected));
    } catch (err) {
      setError(String(err));
    }
  }, [loaded, selected]);

  async function toggleLogin(enabled: boolean) {
    setError('');
    setLogin(undefined);
    try {
      await SetLoginEnabled(enabled);
      setLogin(enabled);
    } catch (err) {
      setLogin(!enabled);
      setError(String(err));
    }
  }

  async function saveSettings(update: Partial<core.RecoveryConfig>) {
    if (!settings || settingsBusy) return;
    setSettingsBusy(true);
    setError('');
    try {
      const config = await LoadConfig();
      const next = core.RecoveryConfig.createFrom({projects: [], delaySeconds: 0, ...config.recovery, ...update});
      config.recovery = next;
      await SaveConfig(config);
      setSettings(next);
    } catch (err) {
      setError(String(err));
    } finally {
      setSettingsBusy(false);
    }
  }

  function setPriority(projectID: string, priority: string) {
    const projects = (settings?.projects ?? []).filter(project => project.projectID !== projectID);
    if (priority) projects.push({projectID, priority});
    return saveSettings({projects});
  }

  async function cancel() {
    try {
      await CancelRecovery();
    } catch (err) {
      setError(String(err));
    }
  }

  function toggle(id: string) {
    setSelected(prev => prev.includes(id) ? prev.filter(item => item !== id) : [...prev, id]);
  }

  return { selected, toggle, feedback, busy, unattended, login, toggleLogin, error, settings, settingsBusy, saveSettings, setPriority, cancel, start: () => start(selected) };
}
