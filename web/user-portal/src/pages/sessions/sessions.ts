import type { BadgeTone } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";

// The caller's sessions (ADR-0161, GET /me/sessions) and the two actions its requester holds
// without any policy: connecting (POST /sessions/{id}/connect, ADR-0011) and terminating
// (DELETE /sessions/{id}, ADR-0017). The portal shows what the server answered and decides
// nothing; every action is the server's to grant or refuse.

export const sessionStatuses = ["pending_approval", "active", "expired", "terminated", "denied"] as const;
export type SessionStatus = (typeof sessionStatuses)[number];

// The colour of a status wherever the portal shows one: "Mes sessions" and "Mes demandes" alike.
export const statusTone: Record<SessionStatus, BadgeTone> = {
  pending_approval: "info", active: "success", expired: "neutral", terminated: "neutral", denied: "danger",
};

export interface MySession {
  id: string;
  status: SessionStatus;
  protocol: string;
  requestedBy: string;
  // The person an administrator opened the session for (ADR-0207); absent for any other session.
  onBehalfOf?: string;
  privilegedAccountId: string;
  justification: string;
  breakGlass: boolean;
  approvalRequired: boolean;
  expiresAt: string;
  // The approval reference it was asked with (ADR-0067), and when it was decided (approved or
  // rejected, ADR-0011, ADR-0138) — absent when nobody decided on it.
  ticket?: string;
  decidedAt?: string;
  // When the request was recorded (ADR-0198). Absent when the server did not give it: the detail
  // page then says nothing about the start.
  createdAt?: string;
}

// holderOf is whose session it is: the person it was opened for, else the one who asked for it. The
// portal shows a person the sessions they hold, never the ones they opened for somebody else.
export const holderOf = (s: MySession): string => s.onBehalfOf ?? s.requestedBy;

export interface SessionsPage { sessions: MySession[]; next: string }

// The one-time SSH ticket (ConnectionTicket): shown, never kept — not in storage, a URL or a log.
export interface SshTicket { host: string; port: number; ticket: string; expiresAt: string }

export const PageSize = 50;
const MaxPage = 100; // the contract's maxItems

const isString = (v: unknown): v is string => typeof v === "string";
const isDate = (v: unknown): v is string => isString(v) && v !== "" && !Number.isNaN(Date.parse(v));

// validSession holds one row to the contract: known fields with their types, a known status, a
// readable deadline. A field the portal does not know is not rendered.
export function validSession(v: unknown): MySession | null {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const s = v as Record<string, unknown>;
  if (!isString(s.id) || s.id === "" || !isString(s.status) || !(sessionStatuses as readonly string[]).includes(s.status)) return null;
  if (!isString(s.protocol) || !isString(s.requestedBy) || !isString(s.privilegedAccountId) || !isString(s.justification)) return null;
  if (typeof s.breakGlass !== "boolean" || !isDate(s.expiresAt)) return null;
  if (s.approvalRequired !== undefined && typeof s.approvalRequired !== "boolean") return null;
  if (s.ticket !== undefined && (!isString(s.ticket) || s.ticket.length > 128)) return null;
  if (s.decidedAt !== undefined && !isDate(s.decidedAt)) return null;
  if (s.decidedBy !== undefined && !isString(s.decidedBy)) return null;
  if (s.onBehalfOf !== undefined && (!isString(s.onBehalfOf) || s.onBehalfOf === "")) return null;
  if (s.createdAt !== undefined && !isDate(s.createdAt)) return null;
  return {
    id: s.id, status: s.status as SessionStatus, protocol: s.protocol, requestedBy: s.requestedBy,
    privilegedAccountId: s.privilegedAccountId, justification: s.justification, breakGlass: s.breakGlass,
    approvalRequired: s.approvalRequired === true, expiresAt: s.expiresAt,
    ...(isString(s.ticket) && s.ticket !== "" ? { ticket: s.ticket } : {}),
    ...(isString(s.decidedAt) ? { decidedAt: s.decidedAt } : {}),
    ...(isString(s.createdAt) ? { createdAt: s.createdAt } : {}),
    ...(isString(s.onBehalfOf) ? { onBehalfOf: s.onBehalfOf } : {}),
  };
}

// validPage rejects a page whole — a row outside the contract, a row of another person, the
// same session twice, more rows than asked — never a partial list (ADR-0161).
export function validPage(v: unknown, requester: string, limit: number): SessionsPage | null {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const p = v as Record<string, unknown>;
  if (!isString(p.next) || p.next.length > 256 || !Array.isArray(p.sessions) || p.sessions.length > Math.min(limit, MaxPage)) return null;
  const seen = new Set<string>();
  const sessions: MySession[] = [];
  for (const raw of p.sessions) {
    const s = validSession(raw);
    if (!s || holderOf(s) !== requester || seen.has(s.id)) return null;
    seen.add(s.id);
    sessions.push(s);
  }
  return { sessions, next: p.next };
}

// validTicket reads an SSH ConnectionTicket. Anything else — a screen attach, a protocol other
// than ssh, an endpoint that is not host:port — is not shown.
export function validTicket(v: unknown): SshTicket | null {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const t = v as Record<string, unknown>;
  if (t.protocol !== undefined && t.protocol !== "ssh") return null;
  if (!isString(t.ticket) || t.ticket === "" || t.ticket.length > 512 || !isDate(t.expiresAt) || !isString(t.proxyEndpoint)) return null;
  const m = /^(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9.-]+):(\d{1,5})$/.exec(t.proxyEndpoint);
  if (!m) return null;
  const port = Number(m[2]);
  if (port < 1 || port > 65535) return null;
  return { host: m[1], port, ticket: t.ticket, expiresAt: t.expiresAt };
}

export function sessionsPath(status: string, before: string): string {
  const q = new URLSearchParams({ limit: String(PageSize) });
  if (status) q.set("status", status);
  if (before) q.set("before", before);
  return `/me/sessions?${q.toString()}`;
}

export async function loadPage(api: Api, requester: string, status: string, before: string, signal: AbortSignal): Promise<SessionsPage | null> {
  return validPage(await api.request<unknown>("GET", sessionsPath(status, before), undefined, signal), requester, PageSize);
}

// One session, by its identifier (GET /sessions/{id}): the requester may always read their own
// without a policy, and the portal shows it only when it is theirs — an answer about another
// identity's session is refused here, as a page carrying one is (ADR-0161). "missing" covers a
// 403 as well as a 404: the server's refusal says nothing about the session, and neither does the
// portal.
export type SessionRead = MySession | "missing" | "expired" | "unavailable";

export async function loadOwnSession(api: Api, requester: string, id: string, signal: AbortSignal): Promise<SessionRead> {
  try {
    const s = validSession(await api.request<unknown>("GET", `/sessions/${encodeURIComponent(id)}`, undefined, signal));
    // Another identity's session is answered like one that does not exist: the page says nothing
    // about it, and nothing of it is rendered.
    if (!s || s.id !== id || holderOf(s) !== requester) return "missing";
    return s;
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) return "expired";
    if (err instanceof ApiError && (err.status === 403 || err.status === 404)) return "missing";
    return "unavailable";
  }
}

// remaining: whole minutes until the deadline, never negative.
export function remainingMinutes(expiresAt: string, now: number): number {
  return Math.max(0, Math.ceil((Date.parse(expiresAt) - now) / 60_000));
}

// The answer of POST /sessions/{id}/connect for a screen (ScreenAttach): the session's own protocol,
// the attach path of that very session, and when it lapses. Anything else opens nothing: the
// screen opens a socket only on the path checked here (and @openbastion/screen checks it again).
export interface ScreenAttach { protocol: "rdp" | "vnc"; attach: string; attachId: string; expiresAt: string }

const opaqueAttachId = /^[A-Za-z0-9_-]{32,64}$/;
const opaqueTicket = /^[A-Za-z0-9_-]{43,128}$/;

export function validScreenAttach(v: unknown, session: Pick<MySession, "id" | "protocol">): ScreenAttach | null {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const a = v as Record<string, unknown>;
  if (Object.keys(a).sort().join(",") !== "attach,attachId,expiresAt,protocol") return null;
  if ((a.protocol !== "rdp" && a.protocol !== "vnc") || a.protocol !== session.protocol) return null;
  if (!isDate(a.expiresAt) || !isString(a.attach)) return null;
  if (!isString(a.attachId) || !opaqueAttachId.test(a.attachId)) return null;
  const m = /^\/sessions\/([^/?#]+)\/screen$/.exec(a.attach);
  if (!m) return null;
  let id: string;
  try {
    id = decodeURIComponent(m[1]);
  } catch {
    return null;
  }
  if (id !== session.id) return null;
  return { protocol: a.protocol, attach: a.attach, attachId: a.attachId, expiresAt: a.expiresAt };
}

// The one-use ticket of that very attach (ADR-0201): it is for a screen, for this protocol and this
// attach, and lapses within thirty seconds. Anything else is never sent.
export function validScreenAttachTicket(v: unknown, attach: Pick<ScreenAttach, "attachId" | "protocol">, now = Date.now()): string | null {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const a = v as Record<string, unknown>;
  if (Object.keys(a).sort().join(",") !== "attachId,channel,expiresAt,protocol,ticket") return null;
  if (a.channel !== "screen" || a.protocol !== attach.protocol || a.attachId !== attach.attachId) return null;
  if (!isString(a.ticket) || !opaqueTicket.test(a.ticket) || !isDate(a.expiresAt)) return null;
  const expiry = Date.parse(a.expiresAt);
  return expiry > now && expiry <= now + 30_000 ? a.ticket : null;
}

// The databases the console queries (ADR-0237). Kept here and not read from @openbastion/workbench,
// whose editor is loaded only with the page that shows it.
export const isWorkbenchProtocol = (protocol: string): boolean => protocol === "postgresql" || protocol === "mysql" || protocol === "redis" || protocol === "mongodb" || protocol === "sqlserver";
export const workbenchPath = (sessionId: string): string => `/sessions/${encodeURIComponent(sessionId)}/workbench`;

// The sessions the web terminal alone opens (ADR-0238): there is no ticket for a client of one's own.
// Kept here for the same reason as the databases: xterm is loaded only with its page.
export const isPodProtocol = (protocol: string): boolean => protocol === "kubernetes";
export const terminalPath = (sessionId: string): string => `/sessions/${encodeURIComponent(sessionId)}/terminal`;

export const isScreenProtocol = (protocol: string): protocol is "rdp" | "vnc" => protocol === "rdp" || protocol === "vnc";


export interface ShadowRequestNotice {
  id: string;
  sessionId: string;
  observerUserId: string;
  requesterUserId: string;
  protocol: "rdp" | "vnc";
  status: "pending_consent" | "notification_required" | "approved" | "rejected" | "active";
  consentMode: "explicit" | "notification_only";
  justification: string;
  ticketReference: string;
  durationMinutes: number;
}

// Only a request addressed to the signed-in requester for this exact active screen session is
// eligible for a persistent banner. Consent mode and status must agree; malformed or cross-user
// projections never become actionable UI.
export function validShadowRequestNotice(value: unknown, session: Pick<MySession, "id" | "protocol">, requester: string): ShadowRequestNotice | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const raw = (value as Record<string, unknown>).request;
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const r = raw as Record<string, unknown>;
  if (typeof r.id !== "string" || !/^shd_[a-f0-9]{32}$/.test(r.id) || r.sessionId !== session.id ||
      r.requesterUserId !== requester || typeof r.observerUserId !== "string" || r.observerUserId === "" || r.observerUserId === requester) return null;
  if (r.protocol !== session.protocol || (r.protocol !== "rdp" && r.protocol !== "vnc")) return null;
  if (r.consentMode !== "explicit" && r.consentMode !== "notification_only") return null;
  const explicitStatuses = ["pending_consent", "approved", "rejected", "active"];
  const notificationStatuses = ["notification_required", "approved", "active"];
  if (typeof r.status !== "string" || !(r.consentMode === "explicit" ? explicitStatuses : notificationStatuses).includes(r.status)) return null;
  if (typeof r.justification !== "string" || typeof r.ticketReference !== "string" ||
      typeof r.durationMinutes !== "number" || !Number.isInteger(r.durationMinutes) || r.durationMinutes < 1 || r.durationMinutes > 60) return null;
  return {
    id: r.id, sessionId: session.id, observerUserId: r.observerUserId, requesterUserId: requester,
    protocol: r.protocol, status: r.status as ShadowRequestNotice["status"],
    consentMode: r.consentMode, justification: r.justification, ticketReference: r.ticketReference,
    durationMinutes: r.durationMinutes,
  };
}
