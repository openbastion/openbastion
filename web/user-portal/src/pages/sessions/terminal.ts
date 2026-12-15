import type { Snippet } from "../../shared/api";

/** Browser-side validation for the ADR-0201 SSH terminal transport. */

export interface TerminalAttach {
  protocol: "ssh";
  attach: string;
  attachId: string;
  expiresAt: string;
}

export interface TerminalAttachTicket {
  ticket: string;
  attachId: string;
  protocol: "ssh";
  channel: "terminal";
  expiresAt: string;
}

const opaqueId = /^[A-Za-z0-9_-]{32,64}$/;
const ticketPattern = /^[A-Za-z0-9_-]{43,128}$/;
const onlyKeys = (value: Record<string, unknown>, keys: readonly string[]) => Object.keys(value).every((key) => keys.includes(key)) && keys.every((key) => Object.hasOwn(value, key));

export function validTerminalAttach(value: unknown, sessionId: string, now = Date.now()): TerminalAttach | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const v = value as Record<string, unknown>;
  if (!onlyKeys(v, ["protocol", "attach", "attachId", "expiresAt"])) return null;
  if (v.protocol !== "ssh" || typeof v.attach !== "string" || !v.attach.startsWith("/") || v.attach.startsWith("//") || typeof v.attachId !== "string" || !opaqueId.test(v.attachId)) return null;
  if (typeof v.expiresAt !== "string" || !Number.isFinite(Date.parse(v.expiresAt)) || Date.parse(v.expiresAt) <= now) return null;
  let url: URL;
  try { url = new URL(v.attach, window.location.origin); } catch { return null; }
  if (url.origin !== window.location.origin || url.search || url.hash || url.username || url.password) return null;
  if (url.pathname !== `/sessions/${encodeURIComponent(sessionId)}/terminal`) return null;
  return { protocol: "ssh", attach: url.pathname, attachId: v.attachId, expiresAt: v.expiresAt };
}

export function validTerminalAttachTicket(value: unknown, attachId: string, now = Date.now()): TerminalAttachTicket | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const v = value as Record<string, unknown>;
  if (!onlyKeys(v, ["ticket", "attachId", "protocol", "channel", "expiresAt"])) return null;
  if (v.protocol !== "ssh" || v.channel !== "terminal" || v.attachId !== attachId) return null;
  if (typeof v.ticket !== "string" || !ticketPattern.test(v.ticket)) return null;
  if (typeof v.expiresAt !== "string" || !Number.isFinite(Date.parse(v.expiresAt))) return null;
  const expiry = Date.parse(v.expiresAt);
  if (expiry <= now || expiry > now + 30_000) return null;
  return { ticket: v.ticket, attachId, protocol: "ssh", channel: "terminal", expiresAt: v.expiresAt };
}

export function terminalWebSocketURL(path: string): string | null {
  if (!path.startsWith("/") || path.startsWith("//")) return null;
  try {
    const url = new URL(path, window.location.origin);
    if (url.origin !== window.location.origin || url.search || url.hash || url.username || url.password) return null;
    if (url.protocol !== "http:" && url.protocol !== "https:") return null;
    url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
    return url.toString();
  } catch { return null; }
}

export function validTerminalAttachAck(data: unknown, attachId: string): boolean {
  if (typeof data !== "string" || data.length > 512) return false;
  try {
    const value: unknown = JSON.parse(data);
    if (!value || typeof value !== "object" || Array.isArray(value)) return false;
    const v = value as Record<string, unknown>;
    return onlyKeys(v, ["type", "protocol", "channel", "attachId"]) && v.type === "attached" && v.protocol === "ssh" && v.channel === "terminal" && v.attachId === attachId;
  } catch { return false; }
}

/**
 * xterm's AttachAddon sends strings for keyboard input. Adapt them to binary UTF-8 frames so
 * the Gateway can reserve text frames for the strictly typed resize control message.
 */
export function terminalAttachSocket(socket: WebSocket): WebSocket {
  const wrappedListeners = new WeakMap<EventListenerOrEventListenerObject, EventListener>();
  return {
    get binaryType() { return socket.binaryType; },
    set binaryType(value: BinaryType) { socket.binaryType = value; },
    get readyState() { return socket.readyState; },
    addEventListener(type: string, listener: EventListenerOrEventListenerObject | null, options?: boolean | AddEventListenerOptions) {
      if (!listener) return;
      if (type !== "message") {
        socket.addEventListener(type, listener, options);
        return;
      }
      const wrapped: EventListener = (event) => {
        const data = (event as MessageEvent).data;
        if (!(data instanceof ArrayBuffer)) {
          socket.close(1002, "unexpected non-binary frame");
          return;
        }
        if (typeof listener === "function") listener.call(socket, event);
        else listener.handleEvent(event);
      };
      wrappedListeners.set(listener, wrapped);
      socket.addEventListener(type, wrapped, options);
    },
    removeEventListener(type: string, listener: EventListenerOrEventListenerObject | null, options?: boolean | EventListenerOptions) {
      if (!listener) return;
      socket.removeEventListener(type, wrappedListeners.get(listener) ?? listener as EventListener, options);
    },
    send(data: string | ArrayBufferLike | Blob | ArrayBufferView) {
      if (typeof data === "string") {
        socket.send(new TextEncoder().encode(data));
      } else if (data instanceof ArrayBuffer || data instanceof Blob) {
        socket.send(data);
      } else if (ArrayBuffer.isView(data)) {
        const bytes = new Uint8Array(data.byteLength);
        bytes.set(new Uint8Array(data.buffer, data.byteOffset, data.byteLength));
        socket.send(bytes.buffer);
      }
    },
  } as unknown as WebSocket;
}

export function safeProgramStatusText(value: string, maxLength = 160): string {
  // Strip bidi controls, C0/C1 controls and invisible format characters before status leaves xterm.
  return [...value.normalize("NFC")]
    .filter((char) => !/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\u034F\uFE00-\uFE0F]/u.test(char))
    .join("")
    .slice(0, maxLength);
}

export function safeTerminalLink(value: string): string | null {
  try {
    const url = new URL(value);
    return url.protocol === "https:" && !url.username && !url.password ? url.toString() : null;
  } catch { return null; }
}

const snippetIDPattern = /^snp_[0-9a-f]{32}$/;
const snippetControl = /[\u0000-\u001f\u007f-\u009f\u2028\u2029]/u;

export function validSnippet(value: unknown): Snippet | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const v = value as Record<string, unknown>;
  if (!onlyKeys(v, ["id", "title", "text", "createdAt", "updatedAt"])) return null;
  if (typeof v.id !== "string" || !snippetIDPattern.test(v.id)) return null;
  if (typeof v.title !== "string" || !v.title.trim() || new TextEncoder().encode(v.title).length > 80 || snippetControl.test(v.title)) return null;
  if (typeof v.text !== "string" || !v.text.trim() || new TextEncoder().encode(v.text).length > 4096 || snippetControl.test(v.text)) return null;
  if (typeof v.createdAt !== "string" || !Number.isFinite(Date.parse(v.createdAt))) return null;
  if (typeof v.updatedAt !== "string" || !Number.isFinite(Date.parse(v.updatedAt))) return null;
  return { id: v.id, title: v.title, text: v.text, createdAt: v.createdAt, updatedAt: v.updatedAt };
}

export function validSnippetList(value: unknown): Snippet[] | null {
  if (!Array.isArray(value) || value.length > 50) return null;
  const snippets: Snippet[] = [];
  const ids = new Set<string>();
  for (const item of value) {
    const snippet = validSnippet(item);
    if (!snippet || ids.has(snippet.id)) return null;
    ids.add(snippet.id);
    snippets.push(snippet);
  }
  return snippets;
}

export function validSnippetListResponse(value: unknown): Snippet[] | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const response = value as Record<string, unknown>;
  if (!onlyKeys(response, ["snippets"])) return null;
  return validSnippetList(response.snippets);
}
