import type { DemoRequest, DemoResource, DemoSession } from "../types";

/** Mock-only adapter. It deliberately has no network transport and cannot authorize real access. */
export interface PrototypeApi {
  listResources(): Promise<DemoResource[]>;
  listSessions(): Promise<DemoSession[]>;
  listRequests(): Promise<DemoRequest[]>;
}
export function createPrototypeApi(data: { resources: DemoResource[]; sessions: DemoSession[]; requests: DemoRequest[] }): PrototypeApi {
  const pause = () => new Promise<void>((resolve) => window.setTimeout(resolve, 180));
  return {
    async listResources() { await pause(); return structuredClone(data.resources); },
    async listSessions() { await pause(); return structuredClone(data.sessions); },
    async listRequests() { await pause(); return structuredClone(data.requests); },
  };
}
