import { projects } from '../../wailsjs/go/models';
import {useLang} from '../i18n';

interface Props { value?: projects.BackendEndpointConfig; disabled?: boolean; onChange: (value: projects.BackendEndpointConfig) => void; }

export function GatewaySettings({value, disabled = false, onChange}: Props) {
  const {lang} = useLang();
  const text = (en: string, id: string) => lang === 'id' ? id : en;
  const endpoint = value ?? projects.BackendEndpointConfig.createFrom({mode:'local', gatewayMode:'direct', apiPrefix:'/api'});
  const prefix = endpoint.apiPrefix || '/api';
  const normalizedPrefix = `/${prefix.split('/').filter(Boolean).join('/')}`;
  const route = endpoint.gatewayMode === 'gateway' ? `${normalizedPrefix} → gateway → backend ${endpoint.stripPrefix ? '/' : normalizedPrefix}` : `${normalizedPrefix} → backend ${endpoint.stripPrefix ? '/' : normalizedPrefix}`;
  const update = (patch: Partial<projects.BackendEndpointConfig>) => onChange(projects.BackendEndpointConfig.createFrom({...endpoint,...patch}));
  return <fieldset disabled={disabled} className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
    <legend className="px-1 font-semibold">{text('Backend API routing', 'Rute API backend')}</legend>
    <label className="grid gap-1">{text('API endpoint', 'Endpoint API')}<select className="panel-input" value={endpoint.mode || 'local'} onChange={event=>update({mode:event.target.value})}>
      <option value="local">{text('Local backend', 'Backend lokal')}</option><option value="tunnel">{text('Direct public API', 'API publik langsung')}</option><option value="external">{text('External API', 'API eksternal')}</option>
    </select></label>
    {endpoint.mode === 'external' && <label className="grid gap-1">{text('External API URL', 'URL API eksternal')}<input type="url" required className="panel-input" value={endpoint.endpointURL || ''} onChange={event=>update({endpointURL:event.target.value})}/></label>}
    {endpoint.mode !== 'external' && <label className="grid gap-1">{text('Gateway route', 'Rute gateway')}<select className="panel-input" value={endpoint.gatewayMode || 'direct'} onChange={event=>update({gatewayMode:event.target.value})}><option value="direct">{text('Direct backend', 'Backend langsung')}</option><option value="gateway">{text('Route through gateway', 'Rute melalui gateway')}</option></select></label>}
    <label className="grid gap-1">{text('API prefix', 'Awalan API')}<input className="panel-input" value={prefix} onChange={event=>update({apiPrefix:event.target.value})}/></label>
    <label className="flex min-h-10 items-center gap-2"><input type="checkbox" checked={!!endpoint.stripPrefix} onChange={event=>update({stripPrefix:event.target.checked})}/>{text('Strip API prefix', 'Hapus awalan API')}</label>
    <p className="text-muted sm:col-span-2" aria-live="polite">{text('Public route preview:', 'Pratinjau rute publik:')} {route}</p>
  </fieldset>;
}
