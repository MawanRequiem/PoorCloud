import { useCallback, useEffect, useState } from 'react';
import { ListRuntimeCatalog, ListRuntimeCandidates } from '../../wailsjs/go/main/App';
import type { projects, runtimes } from '../../wailsjs/go/models';
import { useT } from '../i18n';

export function runtimeName(product: string) {
  return ({node:'Node.js',bun:'Bun',go:'Go',python:'Python',php:'PHP CLI',frankenphp:'FrankenPHP'} as Record<string,string>)[product] ?? product;
}

type Inventory = {
  catalog?: runtimes.RuntimeStatus[];
  candidates?: runtimes.SystemCandidate[];
  catalogError?: string;
  candidatesError?: string;
};

export function useRuntimeInventory(enabled = true) {
  const [inventory, setInventory] = useState<Inventory>({});
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    let active = true;
    setInventory({});
    // Keep system detection independent of catalog availability.
    void (async () => {
      try {
        const catalog = await ListRuntimeCatalog();
        if (active) setInventory(old => ({...old,catalog:catalog ?? []}));
      } catch (err) {
        if (active) setInventory(old => ({...old,catalogError:String(err)}));
      }
    })();
    void (async () => {
      try {
        const candidates = await ListRuntimeCandidates();
        if (active) setInventory(old => ({...old,candidates:candidates ?? []}));
      } catch (err) {
        if (active) setInventory(old => ({...old,candidatesError:String(err)}));
      }
    })();
    return () => { active = false; };
  }, [enabled, revision]);
  const refresh = useCallback(() => setRevision(old => old + 1), []);
  return { ...inventory, refresh };
}

type Service = Pick<projects.ServiceConfig,'serviceID'|'runtime'|'runtimeKind'|'runtimeSelection'|'recipe'>;

export function runtimeChoice(service: Service, inventory: Inventory) {
  const hostedPHP = service.runtime === 'php' && service.recipe?.id === 'php';
  const product = hostedPHP ? 'frankenphp' : service.runtime;
  const name = runtimeName(product);
  const managed = (inventory.catalog ?? []).filter(row => row.catalogEntry.product === product && row.available);
  const candidates = (inventory.candidates ?? []).filter(row => row.product === product);
  // Hosted PHP also checks the exact upstream build and platform at launch.
  const system = hostedPHP ? candidates.find(row => managed.length > 0 && /^FrankenPHP v1\.12\.7 PHP (8\.5\.11 Caddy v2\.11\.7|8\.5\.10 Caddy v2\.11\.4)(?:\s|$)/.test(row.probeOutput)) : candidates[0];
  const selected = service.runtimeSelection?.source === 'managed' ? service.runtimeSelection.catalogID ?? '' : 'system';
  const managedSelection = selected !== 'system' ? managed.find(row => row.catalogEntry.id === selected) : undefined;
  const systemLabel = system ? `System ${name} ${system.version}` : `System ${name}`;
  const detectionPending = (!inventory.candidates && !inventory.candidatesError) || (hostedPHP && !inventory.catalog && !inventory.catalogError);
  const detectionLabel = detectionPending ? 'detecting…' : 'not detected or unsupported';
  const label = selected === 'system' ? service.runtime === 'custom' ? 'Custom executable' : system ? systemLabel : `${systemLabel} (${detectionLabel})` : managedSelection ? `Managed ${name} ${managedSelection.catalogEntry.version}` : `Managed ${selected} (unavailable)`;
  const unavailable = selected !== 'system' ? !managedSelection?.installed : hostedPHP && !system;
  return { hostedPHP, managed, system, selected, label, systemLabel, detectionLabel, unavailable };
}

export function RuntimeSelection({ service, inventory, disabled, onChange }: {
  service: Service;
  inventory: Inventory;
  disabled?: boolean;
  onChange: (value: projects.RuntimeSelectionConfig) => void;
}) {
  const t = useT();
  if (service.runtimeKind === 'docker' || !service.runtime || service.runtime === 'custom') return null;
  const {hostedPHP, managed, system, selected, detectionLabel, unavailable} = runtimeChoice(service, inventory);
  return <div className="min-w-0 space-y-1">
    <label className="grid gap-1">
      {t.runtimeVersionLabel(service.serviceID)}
      <select className="panel-input w-full" value={selected} disabled={disabled} onChange={e=>onChange(e.target.value === 'system' ? {source:'system'} : {source:'managed',catalogID:e.target.value})}>
        <option value="system">{service.runtime === 'custom' ? t.runtimeCustomSystem : t.runtimeSystem(runtimeName(hostedPHP ? 'frankenphp' : service.runtime), system?.version)}{!system ? ` (${detectionLabel === 'detecting…' ? t.runtimeDetecting : t.runtimeUnavailableOrUnsupported})` : ''}</option>
        {managed.map(row=><option key={row.catalogEntry.id} value={row.catalogEntry.id} disabled={!row.installed}>{t.runtimeManaged(runtimeName(row.catalogEntry.product),row.catalogEntry.version)}{row.installed?'':` ${t.runtimeNotInstalled}`}</option>)}
        {selected !== 'system' && !managed.some(row=>row.catalogEntry.id === selected) && <option value={selected} disabled>{t.runtimeUnavailable(selected)}</option>}
      </select>
    </label>
    {selected === 'system' && system && <p className="break-all text-xs text-muted">{t.runtimeDetected} {system.path}. {t.runtimeResolvedAtLaunch}</p>}
    {selected === 'system' && !system && inventory.candidates && !hostedPHP && <p className="text-warn-fg">{t.runtimeNoCompatible}</p>}
    {inventory.catalogError && <p className="text-bad-fg break-words" role="alert">{t.runtimeCatalogUnavailable} {inventory.catalogError}</p>}
    {inventory.candidatesError && <p className="text-bad-fg break-words" role="alert">{t.runtimeDetectionFailed} {inventory.candidatesError}</p>}
    {inventory.catalog === undefined && !inventory.catalogError && <p className="text-muted">{t.runtimeLoading}</p>}
    {unavailable && <p className="text-warn-fg">{t.runtimeSelectedUnavailable}</p>}
    {managed.some(row=>!row.installed) && <p className="text-muted">{t.runtimeInstallSettings}</p>}
    {hostedPHP && <p className="text-muted">{t.runtimeHostedPHP}</p>}
  </div>;
}
