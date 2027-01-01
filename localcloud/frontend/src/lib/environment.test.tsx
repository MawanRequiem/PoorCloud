import {cleanup, render, screen} from '@testing-library/react';
import {afterEach, beforeEach, describe, expect, it} from 'vitest';
import {projects} from '../../wailsjs/go/models';
import {EnvironmentReview} from '../components/EnvironmentReview';
import {GatewaySettings} from '../components/GatewaySettings';
import {LangProvider} from '../i18n';
import {mergeEnvironmentEdits, reviewEnvironment} from './environment';

beforeEach(() => localStorage.setItem('lc-lang', 'en'));
afterEach(() => {cleanup(); localStorage.removeItem('lc-lang');});


describe('Indonesian environment review', () => {
  it('localizes routing and source labels without changing raw values or exposing secrets', () => {
    localStorage.setItem('lc-lang', 'id');
    const endpoint = projects.BackendEndpointConfig.createFrom({
      mode: 'local', endpointURL: 'https://api.example.test/private',
      gatewayMode: 'gateway', apiPrefix: '/v1/private', stripPrefix: true,
    });
    const view = render(<LangProvider><>
      <GatewaySettings value={endpoint} onChange={() => {}} />
      <EnvironmentReview sources={[
        {source: 'Project', values: {API_URL: 'https://api.example.test/private'}},
        {source: 'Service', values: {API_URL: 'https://service.example.test/private'}},
        {source: 'Credential', keys: ['TOKEN']},
      ]} />
    </></LangProvider>);

    expect(screen.getByText('Rute API backend')).toBeTruthy();
    expect(screen.getByLabelText('Rute gateway')).toBeTruthy();
    expect(screen.getByLabelText('Hapus awalan API')).toHaveProperty('checked', true);
    expect(screen.getByLabelText('Tinjauan lingkungan')).toBeTruthy();
    expect(screen.getByText('Layanan menggantikan Proyek')).toBeTruthy();
    const review = screen.getByLabelText('Tinjauan lingkungan');
    expect(review.textContent).not.toContain('https://api.example.test/private');
    expect(review.textContent).not.toContain('https://service.example.test/private');

    view.rerender(<LangProvider><>
      <GatewaySettings value={projects.BackendEndpointConfig.createFrom({
        mode: 'external', endpointURL: 'https://api.example.test/private',
        gatewayMode: 'gateway', apiPrefix: '/v1/private', stripPrefix: true,
      })} onChange={() => {}} />
      <EnvironmentReview sources={[
        {source: 'Project', values: {API_URL: 'https://api.example.test/private'}},
        {source: 'Service', values: {API_URL: 'https://service.example.test/private'}},
        {source: 'Credential', keys: ['TOKEN']},
      ]} />
    </></LangProvider>);
    expect(document.querySelector('select')).toHaveProperty('value', 'external');
    expect(screen.getByLabelText('URL API eksternal')).toHaveProperty('value', 'https://api.example.test/private');
  });
});
describe('environment review helpers', () => {
  it('uses last-wins source order without secret values', () => {
    expect(reviewEnvironment([
      {source:'Global', values:{MODE:'global'}}, {source:'Project', values:{MODE:'project', API:'local'}},
      {source:'Service', values:{MODE:'service'}}, {source:'Credential', keys:['TOKEN']},
      {source:'Endpoint', values:{API:'https://api.example.test'}},
    ])).toEqual([
      {key:'API',sources:['Project','Endpoint'],effectiveSource:'Endpoint'},
      {key:'MODE',sources:['Global','Project','Service'],effectiveSource:'Service'},
      {key:'TOKEN',sources:['Credential'],effectiveSource:'Credential'},
    ]);
  });
  it('allows authorized non-secret bulk edits, rejects duplicate and protected keys', () => {
    expect(mergeEnvironmentEdits({BASE:'yes'},'A=one\nB=two', ['TOKEN'], [], true)).toEqual({BASE:'yes',A:'one',B:'two'});
    expect(() => mergeEnvironmentEdits({},'TOKEN=leak', ['TOKEN'], [], true)).toThrow(/secret/i);
    expect(() => mergeEnvironmentEdits({},'A=one\na=two', [], [], true)).toThrow(/Duplicate/);
    expect(() => mergeEnvironmentEdits({},'A=one', [], [], false)).toThrow(/authorization/i);
  });
  it('rejects endpoint keys and Windows-case variants as protected edits', () => {
    expect(() => mergeEnvironmentEdits({}, 'api_url=https://attacker.test', [], ['API_URL'], true)).toThrow(/engine-managed/i);
    expect(reviewEnvironment([
      {source:'Service',values:{api_url:'service'}},
      {source:'Endpoint',values:{API_URL:'managed'}},
    ], true)).toEqual([{key:'api_url',sources:['Service','Endpoint'],effectiveSource:'Endpoint'}]);
  });
});
