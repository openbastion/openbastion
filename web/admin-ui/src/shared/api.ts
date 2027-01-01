// The client of the public API of the Gateway (docs/api/rest/openapi.yaml), with the bearer token held in memory
// only (ADR-0036 rule 5): never in localStorage, sessionStorage or a cookie — a script injected
// into the page finds nothing to read back.

import type { ConditionKind } from "./conditions";

export class ApiError extends Error {
  // body: the answer decoded as JSON, when it is — a login that needs a second factor carries its
  // challenge there (ADR-0062).
  // retryAfter: the seconds a 429 says to wait (ADR-0016), when it says them — the sign-in page
  // waits as long (ADR-0168).
  constructor(public readonly status: number, message: string, public readonly body?: unknown, public readonly retryAfter?: number) {
    super(message);
  }
}

export type Fetch = (input: string, init?: RequestInit) => Promise<Response>;

export class Api {
  private token: string | null = null;
  private readonly fetchFn: Fetch;

  constructor(fetchFn: Fetch = (i, init) => fetch(i, init)) {
    this.fetchFn = fetchFn;
  }

  setToken(token: string | null): void {
    this.token = token;
  }

  hasToken(): boolean {
    return this.token !== null;
  }

  // credentials stays "omit" for everything but the calls whose answer sets a one-use attach cookie:
  // connectScreen, the Shadow attach ticket and the takeover attach; and the screen attach ticket, which
  // presents the cookie connectScreen left.
  async request<T>(method: string, path: string, body?: unknown, credentials: RequestCredentials = "omit", extraHeaders: Record<string, string> = {}): Promise<T> {
    const headers: Record<string, string> = { ...extraHeaders };
    if (this.token) headers["Authorization"] = `Bearer ${this.token}`;
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const resp = await this.fetchFn(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials,
      cache: "no-store",
    });
    const text = await resp.text();
    if (!resp.ok) {
      throw new ApiError(resp.status, errorMessage(resp.status, text), parseJSON(text), retryAfterOf(resp.headers.get("Retry-After")));
    }
    return (text ? JSON.parse(text) : undefined) as T;
  }

  // POST /sessions/{id}/connect for a graphical session. The answer sets the HttpOnly cookie that
  // attaches the screen (ADR-0071 §7), and a browser ignores Set-Cookie on a call made with
  // credentials "omit": like the other attach calls, this one lets it land.
  //
  // screen is the operator's choice for an RDP session (ADR-0132), sent only when one is made: the
  // Broker resolves it against the account's profile and refuses what the profile does not allow.
  connectScreen(sessionId: string, screen?: ScreenChoice): Promise<ScreenAttach> {
    const body = screen && (screen.channel || screen.colorDepth) ? { screen } : undefined;
    return this.request<ScreenAttach>("POST", `/sessions/${encodeURIComponent(sessionId)}/connect`, body, "same-origin");
  }

  // The screen's one-use ticket (ADR-0201): the attach cookie connectScreen let land and this
  // client's token are both required. An answer for anything but that attach is refused, not sent.
  async screenAttachTicket(sessionId: string, attachId: string): Promise<string> {
    const got = await this.request<ScreenAttachTicket>("POST", `/sessions/${encodeURIComponent(sessionId)}/attach-ticket`, { attachId }, "same-origin");
    if (got?.channel !== "screen" || got.attachId !== attachId || typeof got.ticket !== "string" || !/^[A-Za-z0-9_-]{43,128}$/.test(got.ticket)) throw new Error("invalid screen attach ticket");
    return got.ticket;
  }

  // The ticket of the person's own PostgreSQL client (ADR-0139), held to its contract by the panel.
  connectNativeDatabase(sessionId: string): Promise<unknown> {
    return this.request<unknown>("POST", `${sessionPath(sessionId)}/connect`, { transport: "native" });
  }

  // A terminal (ADR-0201, ADR-0238): the same two calls and the same cookie, each answer held to its
  // contract by the shared pane.
  connectTerminal(sessionId: string): Promise<unknown> {
    return this.request<unknown>("POST", `${sessionPath(sessionId)}/connect`, { transport: "web_terminal" }, "same-origin");
  }

  terminalAttachTicket(sessionId: string, attachId: string): Promise<unknown> {
    return this.request<unknown>("POST", `${sessionPath(sessionId)}/attach-ticket`, { attachId }, "same-origin");
  }

  // A connection of a database workbench (ADR-0237): the same two calls and the same cookie, each
  // answer held to its contract by the shared workbench.
  async connectWorkbench(sessionId: string): Promise<{ attach: string; ticket: string }> {
    const { readAttach, readAttachTicket } = await import("@openbastion/workbench");
    const attach = readAttach(await this.request<unknown>("POST", `${sessionPath(sessionId)}/connect`, { transport: "workbench" }, "same-origin"), sessionId);
    const ticket = attach && readAttachTicket(await this.request<unknown>("POST", `${sessionPath(sessionId)}/attach-ticket`, { attachId: attach.attachId }, "same-origin"), attach);
    if (!attach || !ticket) throw new Error("invalid workbench attach");
    return { attach: attach.attach, ticket };
  }
}

// The path of one account or one session: the identifier is escaped once, as one path segment
// (it comes from the API or from an operator's input, never from this page's markup).
export const accountPath = (id: string): string => `/vault/accounts/${encodeURIComponent(id)}`;
export const declarationPath = (d: { namespace: string; name: string }): string => `/vault/target-declarations/${encodeURIComponent(d.namespace)}/${encodeURIComponent(d.name)}`;
export const sessionPath = (id: string): string => `/sessions/${encodeURIComponent(id)}`;

// Retry-After in seconds only (the Gateway's form); a date or anything else is not a wait.
function retryAfterOf(v: string | null): number | undefined {
  if (!v || !/^\d{1,5}$/.test(v)) return undefined;
  const n = Number(v);
  return n >= 1 ? n : undefined;
}

function parseJSON(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

// errorMessage: what the API said, short — never a page of HTML.
function errorMessage(status: number, text: string): string {
  let msg = text.trim();
  try {
    const parsed = JSON.parse(msg);
    if (parsed && typeof parsed.message === "string") msg = parsed.message;
  } catch {
    // not JSON: the Gateway answers some refusals as plain text
  }
  if (msg.length > 300) msg = msg.slice(0, 300) + "…";
  return msg || `HTTP ${status}`;
}

export interface TokenClaims {
  sub: string;
  username: string;
  roles: string[];
  exp: number;
}

// claims reads the token for display only: the Gateway verifies it, not this page.
export function claims(token: string): TokenClaims | null {
  const part = token.split(".")[1];
  if (!part) return null;
  try {
    const json = atob(part.replace(/-/g, "+").replace(/_/g, "/"));
    const c = JSON.parse(json);
    return { sub: String(c.sub ?? ""), username: String(c.username ?? ""), roles: Array.isArray(c.roles) ? c.roles.map(String) : [], exp: Number(c.exp ?? 0) };
  } catch {
    return null;
  }
}

// A remote site and its agents (ADR-0250).
export interface RemoteSite {
  name: string;
  description: string;
  createdBy: string;
  createdAt: string;
  // None of its enrolled agents is connected since then; absent: one is, or none enrolled.
  unreachableSince?: string;
  agents: RemoteAgent[];
}

export interface RemoteAgent {
  id: string;
  site: string;
  name: string;
  status: "pending" | "connected" | "disconnected" | "revoked";
  keySha256?: string;
  createdBy: string;
  createdAt: string;
  enrolledAt?: string;
  revokedBy?: string;
  revokedAt?: string;
  // version and arch are what the agent says of itself.
  presence: { instance: string; waitingLinks: number; tunnels: number; version: string; arch: string; since: string }[];
}

// Given once: the token of an enrolment is never read again.
export interface RemoteAgentEnrollment {
  agent: RemoteAgent;
  enrollment: { server: string; trustDomain: string; authority: string; token: string; expiresAt: string };
}

// A host whose Security Agent says who enters it (ADR-0251).
export interface MonitoredHost {
  id: string;
  name: string;
  site: string;
  addresses: string[];
  status: "pending" | "reporting" | "silent" | "revoked";
  keySha256?: string;
  createdBy: string;
  createdAt: string;
  enrolledAt?: string;
  revokedBy?: string;
  revokedAt?: string;
  lastSeenAt?: string;
  // What the agent says of itself.
  agentVersion?: string;
  agentArch?: string;
  behindSeconds: number;
}

export interface MonitoredHostEnrollment {
  host: MonitoredHost;
  enrollment: RemoteAgentEnrollment["enrollment"];
}

// What a Security Agent saw: its word, which proves nothing. origin is OpenBastion's.
export interface HostEvent {
  id: number;
  host: string;
  receivedAt: string;
  kind: string;
  at: string;
  until?: string;
  account?: string;
  target?: string;
  method?: string;
  address?: string;
  port?: number;
  key?: string;
  origin?: "session" | "bastion" | "outside" | "pending";
  claimedSession?: string;
  claimRefused?: string;
  program?: string;
  refused?: boolean;
  reason?: string;
  count?: number;
  uid?: number;
  watch?: string;
  file?: { path: string; state: string; owner?: string; mode?: string; size: number; modifiedAt?: string; sha256?: string };
}

export interface HostEventPage {
  items: HostEvent[];
  nextCursor: string;
}

export interface Account {
  id: string;
  name: string;
  username: string;
  targetHost: string;
  // The remote site whose agents reach targetHost (ADR-0250); absent: OpenBastion reaches it itself.
  site?: string;
  protocol: string;
  rotationPolicy: string;
  lastRotatedAt?: string;
  createdAt: string;
  disabledAt?: string;
  // The target's pinned host key and its SHA256 fingerprint (ADR-0039); empty: not pinned.
  hostKey?: string;
  hostKeyFingerprint?: string;
  // A scheduled account's cadence and next rotation (ADR-0040); absent for any other.
  rotationIntervalDays?: number;
  nextRotationAt?: string;
  // Scheduled rotations failed in a row (ADR-0041); absent at 0.
  rotationFailures?: number;
  // A session on the account ended and left a rotation owed (ADR-0044); absent: none.
  rotationOwedSince?: string;
  // The last rotation began then, and what the target took is unknown until the Vault asks it again
  // (ADR-0127); absent: nothing is in doubt.
  rotationUnconfirmedSince?: string;
  // Who answers for the account (ADR-0127); absent: nobody is named.
  owner?: string;
  // The Kubernetes declaration it was adopted from (ADR-0242); absent: none. The account never follows it.
  declaration?: { namespace: string; name: string; state: "current" | "changed" | "withdrawn" };
  // Sessions on the account wait for another person's approval, with a ticket (ADR-0067).
  approvalRequired?: boolean;
  // A graphical target's pinned TLS certificate and the name it is valid for (ADR-0071).
  tlsCertificateSha256?: string;
  targetDomain?: string;
  // An RDP account's screen profile, set by its administrator (ADR-0132); absent: everything
  // allowed, graphics and 32 bpp by default.
  screenProfile?: ScreenProfile;
  // An RDP account's realm and KDCs (ADR-0100): set, its sessions authenticate with Kerberos alone,
  // never NTLM; absent, NTLMv2.
  kerberos?: KerberosSettings;
  // Per-account browser SFTP direction grants (ADR-0202); both default to false.
  browserSftpPolicy?: BrowserSFTPPolicy;
  // Exact destinations for local SSH forwarding (ADR-0204); empty by default.
  sshTunnelPolicy?: SSHTunnelPolicy;
  // Which commands of an SSH or Kubernetes session are permitted, signalled or refused (ADR-0228).
  commandPolicy?: CommandPolicy;
  // How the proxy opens an SSH target (ADR-0226): "certificate" has no stored secret. The line is
  // what its target must hold; absent when the Vault has no authority.
  sshAuthentication?: "password" | "certificate";
  sshAuthorityLine?: string;
  // A database account (ADR-0237): the database it opens, and whether its sessions may write.
  databaseName?: string;
  databaseMode?: "read_only" | "read_write";
  // Who its sessions are on the database (ADR-0240): "per_session", an account made for each connection
  // with the rights of the profile. The number is of those that could not be removed since.
  databaseIdentity?: "shared" | "per_session";
  databaseProfile?: string;
  stuckSessionAccounts?: number;
  // A Kubernetes account (ADR-0238): the cluster it recognises and the container its shell opens in.
  kubernetes?: KubernetesTarget;
}

// An account the Vault made on a database for one connection of a session (ADR-0240).
export interface SessionAccount {
  role: string;
  sessionId: string;
  operatorId: string;
  profile: string;
  state: "creating" | "active" | "removing" | "removed";
  sessionEndsAt: string;
  removingSince?: string;
  attempts?: number;
  reason?: string; // why its last removal failed
}

// What a team declares in Kubernetes (ADR-0242): a proposal, which opens nothing until it is adopted.
export interface TargetDeclaration {
  namespace: string;
  name: string;
  status: "proposed" | "dismissed" | "adopted" | "refused" | "withdrawn";
  digest: string; // names what is shown: a decision gives it back
  changedAt: string;
  problem?: string; // why it is refused
  accountId?: string; // the account adopted from it; with "proposed", from what it was before
  protocol?: string;
  targetHost?: string;
  username?: string;
  databaseName?: string;
  description?: string;
  kubernetes?: KubernetesTarget;
}

export interface TargetDeclarations extends Page<TargetDeclaration> {
  namespaces: { namespace: string; readAt?: string; problem?: string }[];
}

export interface SessionAccounts { items: SessionAccount[]; totalItems: number; maxPendingRemovals: number }

export interface KubernetesTarget {
  certificateAuthority: string;
  serverName: string;
  namespace: string;
  // One of the two: the exact name of a pod, or the labels of those the person chooses among.
  pod?: string;
  podSelector?: string;
  container: string;
  command: string[];
  nodeAccessAllowed: boolean;
}

export interface BrowserSFTPPolicy {
  uploadEnabled: boolean;
  downloadEnabled: boolean;
}

export interface SSHTunnelPolicy {
  destinations: { host: string; port: number }[];
}

export type CommandOutcome = "allow" | "alert" | "review" | "deny";

// The command policy of an SSH account (ADR-0228): a guard-rail against mistakes, applied by the SSH
// Proxy. `otherwise` is what becomes of a command that no rule names.
export interface CommandPolicy {
  rules: { command: string; outcome: CommandOutcome }[];
  otherwise: "allow" | "deny";
}

// What the proxy would do with one line, answered by the proxy's own code.
export interface CommandTrial {
  effect: "sent" | "alerted" | "reviewed" | "refused";
  rule: number; // the rank of the rule that decided, 0 when none did
  otherwise: boolean;
  unreadable: string; // why the line could not be read, empty when it was
  open: boolean; // the shell waits for the rest: the next line continues it
}

// The realm and KDCs of an RDP account (ADR-0100), as the Vault stores them: the realm in upper case,
// each KDC as host:port.
export interface KerberosSettings {
  realm: string;
  kdcs: string[];
}

export type ScreenChannel = "graphics" | "bitmap";
export type ScreenColorDepth = 16 | 32;

export interface SshTicket { host: string; port: number; ticket: string; expiresAt: string }

// The SSH ConnectionTicket returned by POST /sessions/{id}/connect. A malformed response must
// never be shown as a credential or used to build a command.
export function validSshTicket(value: unknown): SshTicket | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const ticket = value as Record<string, unknown>;
  if (ticket.protocol !== undefined && ticket.protocol !== "ssh") return null;
  if (typeof ticket.ticket !== "string" || ticket.ticket === "" || ticket.ticket.length > 512) return null;
  if (typeof ticket.expiresAt !== "string" || ticket.expiresAt === "" || Number.isNaN(Date.parse(ticket.expiresAt))) return null;
  if (typeof ticket.proxyEndpoint !== "string") return null;
  const endpoint = /^(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9.-]+):(\d{1,5})$/.exec(ticket.proxyEndpoint);
  if (!endpoint) return null;
  const port = Number(endpoint[2]);
  if (port < 1 || port > 65535) return null;
  return { host: endpoint[1], port, ticket: ticket.ticket, expiresAt: ticket.expiresAt };
}

// What an RDP account lets its operators choose for their screen (ADR-0132).
export interface ScreenProfile {
  channels: ScreenChannel[];
  defaultChannel: ScreenChannel;
  colorDepths: ScreenColorDepth[];
  defaultColorDepth: ScreenColorDepth;
}

// The operator's choice at "Open the screen"; an absent field is the account's default.
export interface ScreenChoice {
  channel?: ScreenChannel;
  colorDepth?: ScreenColorDepth;
}

export interface Page<T> {
  items: T[];
  page: number;
  pageSize: number;
  totalItems: number;
  truncated?: boolean;
}

export interface SecretActionStepUpChallenge {
  challenge: string;
  expires_in: number;
  factors: ("totp" | "webauthn")[];
  // navigator.credentials.get options, present only when WebAuthn is an admissible factor.
  webauthn?: unknown;
}

export interface Session {
  id: string;
  status: string;
  protocol: string;
  requestedBy: string;
  privilegedAccountId: string;
  justification: string;
  breakGlass: boolean;
  createdAt: string;
  // An ordinary session that waits, or waited, for another person's approval, and its ticket (ADR-0067).
  approvalRequired?: boolean;
  ticket?: string;
  expiresAt: string;
  decidedBy?: string;
  decidedAt?: string;
  // Who the session is for, when requestedBy opened it for somebody else (ADR-0207).
  onBehalfOf?: string;
}

// Who uses the session: the person it was opened for, otherwise whoever asked for it. They alone
// connect to it, and it is they who are watched or taken over from (ADR-0207).
export const sessionHolder = (session: Session): string => session.onBehalfOf || session.requestedBy;

// Whoever asked for the session, or whom it is for: either may end it, neither may approve it.
export const isSessionParty = (session: Session, userId: string | undefined): boolean =>
  Boolean(userId) && (userId === session.requestedBy || userId === session.onBehalfOf);

export interface SessionSearchResult {
  sessions: Session[];
  next: string;
}

export type SessionAlertSeverity = "info" | "low" | "medium" | "high" | "critical";
export type SessionAlertStatus = "unacknowledged" | "acknowledged";

export interface SessionAlert {
  id: string;
  rule_id: string;
  rule_version: string;
  source_event_id: string;
  session_id: string;
  severity: SessionAlertSeverity;
  status: SessionAlertStatus;
  summary: string;
  detected_at: string;
  created_at: string;
  revision: number;
  acknowledged_at?: string;
  acknowledged_by?: string;
  acknowledgement_event_id?: string;
}

export interface SessionAlertPage {
  alerts: SessionAlert[];
  next_cursor?: string;
  has_more: boolean;
}

export interface SessionAlertSummary {
  unacknowledged_count: number;
  by_severity: Record<SessionAlertSeverity, number>;
  as_of: string;
  durable: boolean;
}

export interface RecordingSearchResult {
  searchId: string;
  truncated: boolean;
  sessions: { sessionId: string; hits: { timestamp?: string; command?: string }[] }[];
}

// What connecting to a graphical session gives the page: a path and the attach's identifier, no
// ticket and no proxy address.
export interface ScreenAttach {
  protocol: string;
  attach: string;
  attachId: string;
  expiresAt: string;
}

// The one-use ticket a screen says as its first message (ADR-0201). The page asks for it when the
// socket opens and keeps it nowhere.
export interface ScreenAttachTicket {
  ticket: string;
  attachId: string;
  protocol: string;
  channel: string;
  expiresAt: string;
}

// One segment of a session's screen recording (GET /sessions/{id}/recording/video/segments/{first}).
export interface VideoRecordingSegment {
  sessionId: string;
  firstSequence: number;
  lastSequence: number;
  complete: boolean;
  frames: { timestamp: string; frameData: string; codec: string }[];
}

// A metadata-only event alongside a screen recording (ADR-0111). It never contains
// secret material; secret_injection_started records an attempt, not its outcome.
export interface VideoRecordingEvent {
  eventId: string;
  sessionId: string;
  // A Vault secret typed by the proxy (ADR-0097), or an operator's password (ADR-0133).
  eventType: "secret_injection_started" | "secret_paste_started";
  protocol: "vnc" | "rdp";
  source: "vault" | "operator";
  accountId: string;
  occurredAt: string;
  // An operator's password: its size and salted fingerprint, never its text (ADR-0133 §4).
  pasteBytes?: number;
  pasteSalt?: string;
  pasteSha256?: string;
}

export interface VideoRecordingEventPage {
  events: VideoRecordingEvent[];
  nextCursor?: string;
}

// Consecutive inputs of one author in a screen recording (ADR-0206). Outside a takeover, only the
// session's own user types and there is neither request nor mode.
export interface VideoInputRun {
  actorUserId: string;
  actorKind: "requester" | "administrator" | "system";
  takeoverRequestId?: string;
  takeoverMode?: "shared" | "exclusive";
  firstSequence: number;
  lastSequence: number;
  startedAt: string;
  endedAt: string;
  inputCount: number;
  keyCount: number;
  pointerCount: number;
}

export interface VideoInputRunPage {
  runs: VideoInputRun[];
  nextCursor?: string;
}

// A line of a shell has no kind; a database session records its statements and their outcomes (ADR-0237).
export interface RecordedEntry {
  timestamp: string;
  command: string;
  kind?: "statement" | "outcome";
  statement?: number;
  outcome?: { state: "ok" | "error" | "cancelled" | "refused" | "unknown"; durationMs: number; rows: number; code?: string };
}

export interface RecordingPage {
  sessionId: string;
  entries: RecordedEntry[];
  page: number;
  pageSize: number;
  totalEntries: number;
}


// Read-only projection of immutable Vault secret-injection audit evidence (ADR-0112/0113).
export interface SecretInjectionOutcome {
  injection_id: string;
  session_id: string;
  account_id: string;
  protocol: "ssh" | "rdp" | "vnc";
  emitter?: string;
  status: "completed" | "failed" | "outcome_unknown";
  reason?: string;
  started_at?: string;
  finished_at?: string;
  start_event_id?: string;
  result_event_id?: string;
}

export interface SecretInjectionReconciliation {
  outcomes: SecretInjectionOutcome[];
  coverage: "retained_audit_chain" | "verified_archives_and_retained_chain";
  archived_history_excluded: boolean;
  scanned_events: number;
  archived_events: number;
  has_more: boolean;
  next_before?: string;
}

// GET /reports/privileged-activity (ADR-0160): aggregates of a closed period, counted on the
// verified audit history. No actor, account or target is in it.
export interface ActivityDecisionCounts { requested: number; approved: number; rejected: number }
export interface ActivitySeverityCounts { info: number; low: number; medium: number; high: number; critical: number; unknown: number }
export interface PrivilegedActivityReport {
  version: 1;
  from: string;
  to: string;
  events_in_period: number;
  first_event_id?: string;
  last_event_id?: string;
  last_event_hash?: string;
  by_action: { action: string; succeeded: number; failed: number }[];
  sessions: { protocol: string; created: number; connected: number; terminated: number; expired: number }[];
  approvals: ActivityDecisionCounts;
  break_glass: ActivityDecisionCounts;
  secret_injections: { completed: number; failed: number; outcome_unknown: number };
  alerts: { detected: ActivitySeverityCounts; acknowledged: ActivitySeverityCounts };
}
export interface ServedPrivilegedActivityReport {
  report: PrivilegedActivityReport;
  report_digest: string;
  as_of: string;
  coverage: "retained_audit_chain" | "verified_archives_and_retained_chain";
  scanned_events: number;
  archived_events: number;
  served_event_id: string;
}

// GET /audit/events and /audit/events/{eventId} (ADR-0212): the journal's allowlist of fields.
// resourceWithheld: the resource of a sign-in event is what was typed as a login name, sometimes a
// password; the server keeps it. signature is given by the detail alone.
export interface AuditEvent {
  id: string;
  timestamp: string;
  actor: string;
  action: string;
  resourceType: string;
  resourceId: string;
  resourceWithheld: boolean;
  result: "success" | "failure";
  emitter: string;
  signature?: string;
  // The reason and the batch of a grouped termination (ADR-0224), given by the detail alone.
  terminationReason?: string;
  terminationBatchId?: string;
  // Who opened a session for somebody else, and for whom (ADR-0207), given by the detail alone.
  requestedBy?: string;
  onBehalfOf?: string;
}
export interface AuditEventPage extends Page<AuditEvent> { dateFrom: string; dateTo: string; asOf: string }

// POST /sessions/terminate (ADR-0224): what became of each session of the batch.
export const terminationOutcomes = ["terminated", "forbidden", "not_found", "not_active", "unavailable", "revocation_pending"] as const;
export type TerminationOutcome = (typeof terminationOutcomes)[number];

// GET /me/accounts (ADR-0161): the accounts the caller may open a session on, as the
// Authorization Service decides — never a target address or a login name. unmet: the conditions that close
// the account now (ADR-0236).
export interface UsableAccount { id: string; name: string; protocol: string; approvalRequired: boolean; unmet?: ConditionKind[] }
export interface UsableAccounts { accounts: UsableAccount[]; truncated: boolean }
