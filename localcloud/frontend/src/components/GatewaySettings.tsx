import { projects } from '../../wailsjs/go/models';

interface Props { value?: projects.BackendEndpointConfig; disabled?: boolean; onChange: (value: projects.BackendEndpointConfig) => void; }

export function GatewaySettings({value, disabled = false, onChange}: Props) {
  const endpoint = value ?? projects.BackendEndpointConfig.createFrom({mode:'local', gatewayMode:'direct', apiPrefix:'/api'});
  const prefix = endpoint.apiPrefix || '/api';
  const normalizedPrefix = `/${prefix.split('/').filter(Boolean).join('/')}`;
  const route = endpoint.gatewayMode === 'gateway' ? `${normalizedPrefix} → gateway → backend ${endpoint.stripPrefix ? '/' : normalizedPrefix}` : `${normalizedPrefix} → backend ${endpoint.stripPrefix ? '/' : normalizedPrefix}`;
  const update = (patch: Partial<projects.BackendEndpointConfig>) => onChange(projects.BackendEndpointConfig.createFrom({...endpoint,...patch}));
  return <fieldset disabled={disabled} className="grid gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
    <legend className="px-1 font-semibold">Backend API routing</legend>
    <label className="grid gap-1">API endpoint<select aria-label="API endpoint" className="panel-input" value={endpoint.mode || 'local'} onChange={event=>update({mode:event.target.value})}>
      <option value="local">Local backend</option><option value="tunnel">Direct public API</option><option value="external">External API</option>
    </select></label>
    {endpoint.mode === 'external' && <label className="grid gap-1">External API URL<input aria-label="External API URL" type="url" required className="panel-input" value={endpoint.endpointURL || ''} onChange={event=>update({endpointURL:event.target.value})}/></label>}
    {endpoint.mode !== 'external' && <label className="grid gap-1">Gateway route<select aria-label="Gateway route" className="panel-input" value={endpoint.gatewayMode || 'direct'} onChange={event=>update({gatewayMode:event.target.value})}><option value="direct">Direct backend</option><option value="gateway">Route through gateway</option></select></label>}
    <label className="grid gap-1">API prefix<input aria-label="API prefix" className="panel-input" value={prefix} onChange={event=>update({apiPrefix:event.target.value})}/></label>
    <label className="flex min-h-10 items-center gap-2"><input aria-label="Strip API prefix" type="checkbox" checked={!!endpoint.stripPrefix} onChange={event=>update({stripPrefix:event.target.checked})}/>Strip API prefix</label>
    <p className="text-muted sm:col-span-2" aria-live="polite">Public route preview: {route}</p>
  </fieldset>;
}
