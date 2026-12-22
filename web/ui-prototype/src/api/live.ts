// Client minimal de l'API publique d'OpenBastion, réservé à l'onglet « API réelle » du tiroir
// d'inspection (ADR-0195 : la maquette n'est jamais livrée en production).
//
// Le jeton d'accès reste en mémoire uniquement — jamais dans localStorage, sessionStorage ni un
// cookie — comme dans l'Admin UI (ADR-0036 règle 5). Aucune valeur de jeton n'est journalisée.

export class LiveApiError extends Error {
  constructor(
    public readonly status: number,
    message: string,
    public readonly body?: unknown,
    public readonly retryAfter?: number,
  ) {
    super(message);
  }
}

export interface LiveClaims {
  sub: string;
  username: string;
  roles: string[];
  exp: number;
}

export interface LiveSession {
  id: string;
  status: string;
  protocol: string;
  requestedBy: string;
  privilegedAccountId: string;
  justification: string;
  breakGlass: boolean;
  approvalRequired?: boolean;
  ticket?: string;
  createdAt: string;
  expiresAt: string;
  decidedBy?: string;
  decidedAt?: string;
  breakGlassReview?: {
    owed: boolean;
    reviewedBy?: string;
    reviewedAt?: string;
    outcome?: string;
  };
}

export interface LiveAccount {
  id: string;
  name: string;
  username: string;
  targetHost: string;
  protocol: string;
  rotationPolicy: string;
  lastRotatedAt?: string;
  createdAt: string;
  hostKey?: string;
  hostKeyFingerprint?: string;
  tlsCertificateSha256?: string;
  targetDomain?: string;
  approvalRequired?: boolean;
}

export interface LiveRecordingPage {
  sessionId: string;
  entries: { timestamp: string; command: string }[];
  page: number;
  pageSize: number;
  totalEntries: number;
}

export interface LiveVideoEvent {
  eventId: string;
  sessionId: string;
  eventType: "secret_injection_started" | "secret_paste_started";
  protocol: "vnc" | "rdp";
  source: "vault" | "operator";
  accountId: string;
  occurredAt: string;
  pasteBytes?: number;
  pasteSalt?: string;
  pasteSha256?: string;
}

export interface LiveVideoEventPage {
  events: LiveVideoEvent[];
  nextCursor?: string;
}

let token: string | null = null;

export function hasLiveToken(): boolean {
  return token !== null;
}

export function clearLiveToken(): void {
  token = null;
}

// claims lit le jeton pour l'affichage seulement : la Gateway le vérifie, pas cette page.
export function liveClaims(): LiveClaims | null {
  if (!token) return null;
  const part = token.split(".")[1];
  if (!part) return null;
  try {
    const binary = atob(part.replace(/-/g, "+").replace(/_/g, "/"));
    const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0));
    const payload = JSON.parse(new TextDecoder().decode(bytes)) as Record<string, unknown>;
    return {
      sub: String(payload.sub ?? ""),
      username: String(payload.username ?? ""),
      roles: Array.isArray(payload.roles) ? payload.roles.map(String) : [],
      exp: Number(payload.exp ?? 0),
    };
  } catch {
    return null;
  }
}

function retryAfterOf(value: string | null): number | undefined {
  if (!value || !/^\d{1,5}$/.test(value)) return undefined;
  const seconds = Number(value);
  return seconds >= 1 ? seconds : undefined;
}

function parseJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

function errorMessage(status: number, text: string): string {
  let message = text.trim();
  const parsed = parseJson(message);
  if (parsed && typeof parsed === "object") {
    const record = parsed as Record<string, unknown>;
    if (typeof record.message === "string" && record.message.trim()) message = record.message;
    else if (typeof record.error === "string" && record.error.trim()) message = record.error;
  }
  if (message.length > 300) message = `${message.slice(0, 300)}…`;
  return message || `HTTP ${status}`;
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  if (token) {
    const claims = liveClaims();
    if (claims && claims.exp > 0 && claims.exp * 1000 <= Date.now()) {
      token = null;
      throw new LiveApiError(401, "Jeton expiré — reconnectez-vous.");
    }
  }
  const headers: Record<string, string> = {};
  if (token) headers["Authorization"] = `Bearer ${token}`;
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const response = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: "omit",
    cache: "no-store",
  });
  const text = await response.text();
  if (!response.ok) {
    throw new LiveApiError(
      response.status,
      errorMessage(response.status, text),
      parseJson(text),
      retryAfterOf(response.headers.get("Retry-After")),
    );
  }
  return (text ? JSON.parse(text) : undefined) as T;
}

export async function liveLogin(username: string, password: string): Promise<LiveClaims> {
  let response: { accessToken?: string };
  try {
    response = await request<{ accessToken?: string }>("POST", "/auth/login", { username, password });
  } catch (error) {
    if (error instanceof LiveApiError && error.status === 401) {
      const body = error.body as Record<string, unknown> | undefined;
      if (body && typeof body.mfa === "string") {
        throw new LiveApiError(
          401,
          "Second facteur requis (MFA) : la maquette ne le gère pas. Utilisez un compte sans MFA.",
          error.body,
        );
      }
    }
    throw error;
  }
  if (!response?.accessToken) {
    throw new LiveApiError(502, "Réponse de connexion sans jeton d'accès.");
  }
  token = response.accessToken;
  const claims = liveClaims();
  if (!claims) {
    token = null;
    throw new LiveApiError(502, "Jeton d'accès illisible.");
  }
  return claims;
}

const encode = encodeURIComponent;
export const liveSessionPath = (id: string): string => `/sessions/${encode(id)}`;

export function liveSession(id: string): Promise<LiveSession> {
  return request<LiveSession>("GET", liveSessionPath(id));
}

export function liveAccount(id: string): Promise<LiveAccount> {
  return request<LiveAccount>("GET", `/vault/accounts/${encode(id)}`);
}

export function liveRecording(id: string, page = 1, pageSize = 20): Promise<LiveRecordingPage> {
  return request<LiveRecordingPage>(
    "GET",
    `${liveSessionPath(id)}/recording?page=${encode(String(page))}&pageSize=${encode(String(pageSize))}`,
  );
}

export function liveVideoEvents(id: string, limit = 50): Promise<LiveVideoEventPage> {
  return request<LiveVideoEventPage>(
    "GET",
    `${liveSessionPath(id)}/recording/video/events?limit=${encode(String(limit))}`,
  );
}
