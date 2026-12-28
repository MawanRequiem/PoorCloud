import {describe, expect, it} from 'vitest';
import {mergeEnvironmentEdits, reviewEnvironment} from './environment';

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
