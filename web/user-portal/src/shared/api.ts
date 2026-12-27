// The portal's client of the public API (ADR-0075 § 6): the Gateway only, on the same origin, the
// token in memory only — never written to storage, a URL or a log. The portal does not import the
// Admin UI's client (ADR-0075 § 1); a shared api-client package comes when both need the same one.

export class ApiError extends Error {
  // body: the answer decoded as JSON, when it is — a login that needs a second factor carries its
  // challenge there (ADR-0062).
  // retryAfter: the seconds a 429 says to wait (ADR-0016), when it says them.
  constructor(public readonly status: number, message: string, public readonly body?: unknown, public readonly retryAfter?: number) {
    super(message);
  }
}

export type Fetch = (input: string, init?: RequestInit) => Promise<Response>;

export interface Snippet {
  id: string;
  title: string;
  text: string;
  createdAt: string;
  updatedAt: string;
}

export interface SnippetInput {
  title: string;
  text: string;
}


export class Api {
  private token: string | null = null;
  private readonly fetchFn: Fetch;

  constructor(fetchFn: Fetch = (i, init) => fetch(i, init)) {
    this.fetchFn = fetchFn;
  }

  setToken(token: string | null): void {
    this.token = token;
  }

  // signal: a read the page no longer needs is cancelled, not left to land (ADR-0075 § 8).
  request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
    return this.send<T>(method, path, body, signal, "omit", this.token);
  }

  // A read belongs to the identity that started it, even if sign-out or another sign-in changes
  // the client's current token before React runs the effect. Never let a delayed read inherit a
  // different identity's credentials.
  requestWithToken<T>(token: string, method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
    return this.send<T>(method, path, body, signal, "omit", token);
  }

  // POST /sessions/{id}/connect for a screen (ADR-0162): its answer sets the HttpOnly attach cookie
  // of the session, limited to /sessions/{id} (ADR-0201). A browser ignores Set-Cookie on a call made
  // with credentials "omit": the calls of an attach, and only they, let it land. The page never reads
  // that cookie; it is the browser that gives it back to the ticket request and to the WebSocket.
  connectScreen<T>(sessionId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/connect`, undefined, undefined, "same-origin", this.token);
  }

  // The one-use ticket of that screen (ADR-0201): the cookie above and the in-memory Bearer are both
  // required, and the cookie alone no longer opens a screen.
  createScreenAttachTicket<T>(sessionId: string, attachId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/attach-ticket`, { attachId }, undefined, "same-origin", this.token);
  }

  // Browser SSH: the Gateway retains the proxy ticket and sets its opaque HttpOnly attach cookie.
  // The bearer remains in memory and is never placed in the WebSocket URL or subprotocol.
  connectTerminal<T>(sessionId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/connect`, { transport: "web_terminal" }, undefined, "same-origin", this.token);
  }

  // The cookie from connectTerminal and the in-memory Bearer are both required by the Gateway.
  createTerminalAttachTicket<T>(sessionId: string, attachId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/attach-ticket`, { attachId }, undefined, "same-origin", this.token);
  }

  // A connection of a database workbench (ADR-0237): the same cookie, then the same ticket request.
  connectWorkbench<T>(sessionId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/connect`, { transport: "workbench" }, undefined, "same-origin", this.token);
  }

  // The ticket of the person's own PostgreSQL client (ADR-0139): no cookie, it is not for the browser.
  connectNativeDatabase<T>(sessionId: string): Promise<T> {
    return this.request<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/connect`, { transport: "native" });
  }

  createWorkbenchAttachTicket<T>(sessionId: string, attachId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/attach-ticket`, { attachId }, undefined, "same-origin", this.token);
  }

  // Browser SFTP uses a separate channel and one-use attach ticket (ADR-0202).
  connectSFTP<T>(sessionId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/connect`, { transport: "web_sftp" }, undefined, "same-origin", this.token);
  }

  createSFTPAttachTicket<T>(sessionId: string, attachId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/sftp/attach-ticket`, { attachId }, undefined, "same-origin", this.token);
  }

  // Acknowledge only after the persistent notification-only Shadow banner is rendered.
  // The Gateway derives requester identity from the in-memory Bearer; the browser sends no body.
  acknowledgeShadowNotification<T>(sessionId:string,requestId:string):Promise<T>{
    return this.send<T>("POST",`/sessions/${encodeURIComponent(sessionId)}/shadow-requests/${encodeURIComponent(requestId)}/notification-ack`,undefined,undefined,"omit",this.token);
  }

  endShadowObservation<T>(sessionId: string, requestId: string): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/shadow-requests/${encodeURIComponent(requestId)}/end`, undefined, undefined, "omit", this.token);
  }

  decideShadowRequest<T>(sessionId: string, requestId: string, decision: "approve" | "reject"): Promise<T> {
    return this.send<T>("POST", `/sessions/${encodeURIComponent(sessionId)}/shadow-requests/${encodeURIComponent(requestId)}/decision`, { decision }, undefined, "omit", this.token);
  }

  // Personal snippets are server-owned by the verified Bearer identity (ADR-0203).
  listSnippets(signal?: AbortSignal): Promise<{ snippets: Snippet[] }> {
    return this.request<{ snippets: Snippet[] }>("GET", "/snippets", undefined, signal);
  }

  createSnippet(input: SnippetInput): Promise<Snippet> {
    return this.request<Snippet>("POST", "/snippets", input);
  }

  updateSnippet(snippetId: string, input: SnippetInput): Promise<Snippet> {
    return this.request<Snippet>("PUT", "/snippets/" + encodeURIComponent(snippetId), input);
  }

  deleteSnippet(snippetId: string): Promise<void> {
    return this.request<void>("DELETE", "/snippets/" + encodeURIComponent(snippetId));
  }

  private async send<T>(method: string, path: string, body: unknown, signal: AbortSignal | undefined, credentials: RequestCredentials, token: string | null): Promise<T> {
    const headers: Record<string, string> = {};
    if (token) headers["Authorization"] = `Bearer ${token}`;
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const resp = await this.fetchFn(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials,
      cache: "no-store",
      signal,
    });
    const text = await resp.text();
    if (!resp.ok) throw new ApiError(resp.status, errorMessage(resp.status, text), parseJSON(text), retryAfterOf(resp.headers.get("Retry-After")));
    return (text ? JSON.parse(text) : undefined) as T;
  }
}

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

export interface Who {
  sub: string;
  username: string;
  roles: string[];
  exp: number;
}

// who reads the token for display only: the Gateway verifies it, not this page.
export function who(token: string): Who | null {
  const part = token.split(".")[1];
  if (!part) return null;
  try {
    const c = JSON.parse(atob(part.replace(/-/g, "+").replace(/_/g, "/")));
    return { sub: String(c.sub ?? ""), username: String(c.username ?? ""), roles: Array.isArray(c.roles) ? c.roles.map(String) : [], exp: Number(c.exp ?? 0) };
  } catch {
    return null;
  }
}
