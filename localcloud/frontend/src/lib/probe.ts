import { EventsOn } from "../../wailsjs/runtime/runtime";

// Resolves when an event arrives whose payload matches; rejects on timeout.
// The subscription is cleaned up on both paths.
export function waitForEvent<T>(
  event: string,
  match: (data: T) => boolean,
  timeoutMs: number,
): Promise<T> {
  return new Promise((resolve, reject) => {
    let timer: ReturnType<typeof setTimeout>;
    const unsub = EventsOn(event, (data: T) => {
      if (match(data)) {
        unsub();
        clearTimeout(timer);
        resolve(data);
      }
    });
    timer = setTimeout(() => {
      unsub();
      reject(new Error("timeout"));
    }, timeoutMs);
  });
}

// A dev server needs a few seconds to bind its port after the process
// starts. Poll until something accepts the TCP connection. no-cors keeps
// the request valid across the webview origin; connection-refused still
// rejects, which is all we care about.
export async function waitForPort(
  port: number,
  timeoutMs = 45000,
  intervalMs = 700,
): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      await fetch(`http://127.0.0.1:${port}/`, {
        mode: "no-cors",
        cache: "no-store",
        signal: AbortSignal.timeout(2000),
      });
      return;
    } catch {
      // Not up yet; keep polling until the deadline.
    }
    await new Promise((r) => setTimeout(r, intervalMs));
  }
  throw new Error(`port ${port} did not answer within ${Math.round(timeoutMs / 1000)}s`);
}
