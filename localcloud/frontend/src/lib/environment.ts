export function formatEnvironment(values?: Record<string, string>) {
  return Object.entries(values ?? {}).sort(([a], [b]) => a.localeCompare(b)).map(([key, value]) => `${key}=${value}`).join('\n');
}
export function parseEnvironment(text: string): Record<string, string> {
  const entries: [string, string][] = [];
  const keys = new Set<string>();
  for (const line of text.split(/\r?\n/)) {
    if (!line.trim() || line.trimStart().startsWith('#')) continue;
    const separator = line.indexOf('=');
    const key = line.slice(0, separator).trim();
    if (separator < 1 || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) throw new Error('Use one NAME=value assignment per line.');
    if (keys.has(key.toUpperCase())) throw new Error(`Duplicate variable: ${key}`);
    keys.add(key.toUpperCase());
    entries.push([key, line.slice(separator + 1)]);
  }
  return Object.fromEntries(entries);
}

export type EnvironmentSource = {source: string; values?: Record<string, string>; keys?: string[]};
export type EnvironmentReviewRow = {key: string; sources: string[]; effectiveSource: string};
export function reviewEnvironment(sources: EnvironmentSource[], caseInsensitive = false): EnvironmentReviewRow[] {
  const rows = new Map<string, EnvironmentReviewRow>();
  for (const {source, values = {}, keys = []} of sources) {
    for (const key of [...Object.keys(values), ...keys]) {
      const id = caseInsensitive ? key.toUpperCase() : key;
      const existing = rows.get(id);
      if (existing) {
        existing.sources.push(source);
        existing.effectiveSource = source;
      } else rows.set(id, {key, sources: [source], effectiveSource: source});
    }
  }
  return [...rows.values()].sort((a, b) => a.key.localeCompare(b.key));
}

export function mergeEnvironmentEdits(current: Record<string, string>, text: string, protectedKeys: string[], endpointKeys: string[], authorized: boolean): Record<string, string> {
  if (!authorized) throw new Error('Environment edits require project settings authorization.');
  const edits = parseEnvironment(text);
  const protectedSet = new Set([...protectedKeys, ...endpointKeys].map(key => key.toUpperCase()));
  for (const key of Object.keys(edits)) if (protectedSet.has(key.toUpperCase())) throw new Error(`${key} is an engine-managed or secret variable and cannot be bulk edited.`);
  return {...current, ...edits};
}

export function validateEnvironmentEdits(original: Record<string, string>, text: string, protectedKeys: string[], endpointKeys: string[]): Record<string, string> {
  const edits = parseEnvironment(text);
  const protectedSet = new Set([...protectedKeys, ...endpointKeys].map(key => key.toUpperCase()));
  const originalByKey = new Map(Object.entries(original).map(([key, value]) => [key.toUpperCase(), value]));
  for (const [key, value] of Object.entries(edits)) {
    if (protectedSet.has(key.toUpperCase()) && originalByKey.get(key.toUpperCase()) !== value) throw new Error(`${key} is an engine-managed or secret variable and cannot be edited.`);
  }
  return edits;
}

export function draftEnvironmentImpact(input: {
  windows: boolean;
  originalInherit: boolean;
  draftInherit: boolean;
  originalGlobal?: Record<string, string>;
  draftGlobal?: Record<string, string>;
  originalProject?: Record<string, string>;
  draftProject?: Record<string, string>;
  originalService?: Record<string, string>;
  draftService?: Record<string, string>;
  secretKeys?: string[];
  endpointKeys?: string[];
}) {
  const normalize = (key: string) => input.windows ? key.toUpperCase() : key;
  const effective = (inherit: boolean, global: Record<string, string> = {}, project: Record<string, string> = {}, service: Record<string, string> = {}) => {
    const values = new Map<string, string>();
    if (inherit) {
      for (const [key, value] of Object.entries(global)) values.set(normalize(key), value);
      for (const [key, value] of Object.entries(project)) values.set(normalize(key), value);
    }
    for (const [key, value] of Object.entries(service)) values.set(normalize(key), value);
      for (const key of [...(input.secretKeys ?? []), ...(input.endpointKeys ?? [])]) values.delete(normalize(key));
    return values;
  };
  const original = effective(input.originalInherit, input.originalGlobal, input.originalProject, input.originalService);
  const draft = effective(input.draftInherit, input.draftGlobal, input.draftProject, input.draftService);
  return {
    changed: original.size !== draft.size || [...original].some(([key, value]) => draft.get(key) !== value),
  };
}
