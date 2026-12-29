import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import test from 'node:test';

const panelUrl = new URL('./PoorCloud-panel.html', import.meta.url);
const source = (await readFile(panelUrl, 'utf8')).replace(/\r\n?/g, '\n');
const payloads = (tag) => [...source.matchAll(new RegExp(`<${tag}\\b([^>]*)>([\\s\\S]*?)<\\/${tag}>`, 'gi'))];
const digest = (text) => createHash('sha256').update(text).digest('base64');
const policy = source.match(/<meta\b(?=[^>]*\bhttp-equiv=["']Content-Security-Policy["'])[^>]*\bcontent="([^"]+)"[^>]*>/i)?.[1];
assert.ok(policy, 'expected a CSP meta content attribute');
const directives = new Map(policy.split(';').map((directive) => {
  const [name, ...values] = directive.trim().split(/\s+/);
  return [name, values];
}));
test('CSP allows only the actual inline script and style payloads', () => {
  assert.deepEqual(directives.get('default-src'), ["'none'"]);
  for (const tag of ['script', 'style']) {
    const matches = payloads(tag);
    assert.equal(matches.length, 1, `expected one inline ${tag} payload`);
    assert.deepEqual(directives.get(`${tag}-src`), [`'sha256-${digest(matches[0][2])}'`]);
  }
});
test('a one-character payload change breaks the unchanged CSP policy', () => {
  for (const tag of ['script', 'style']) {
    const payload = payloads(tag)[0][2];
    const changed = `${payload[0] === ' ' ? '!' : ' '}${payload.slice(1)}`;
    assert.notEqual(`'sha256-${digest(changed)}'`, directives.get(`${tag}-src`)[0]);
  }
});

test('contains no unsafe script directives or eval calls', () => {
  assert.doesNotMatch(source, /\bunsafe-eval\b|\beval\s*\(|\bnew\s+Function\s*\(/i);
  assert.doesNotMatch(source, /\bscript-src\b[^;]*\bunsafe-(?:inline|eval)\b/i);
});

test('contains no inline event-handler attributes', () => {
  assert.doesNotMatch(source, /\son[a-z][\w:-]*\s*=/i);
});

test('contains no inline style attributes, including JavaScript templates', () => {
  assert.doesNotMatch(source, /\bstyle\s*=/i);
});

test('adds no external scripts', () => {
  for (const [, attributes] of payloads('script')) {
    assert.doesNotMatch(attributes, /\bsrc\s*=/i);
  }
});
