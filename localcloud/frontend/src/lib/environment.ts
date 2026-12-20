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
