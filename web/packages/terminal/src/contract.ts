/**
 * Browser-side validation of the web terminal: SSH (ADR-0201), and a shell in a Kubernetes pod
 * (ADR-0238), which is the same stream through another proxy.
 */
export type TerminalProtocol = "ssh" | "kubernetes";

export interface TerminalAttach {
  protocol: TerminalProtocol;
  attach: string;
  attachId: string;
  expiresAt: string;
}

export interface TerminalAttachTicket {
  ticket: string;
  attachId: string;
  protocol: TerminalProtocol;
  channel: "terminal";
  expiresAt: string;
}

const opaqueId = /^[A-Za-z0-9_-]{32,64}$/;
const ticketPattern = /^[A-Za-z0-9_-]{43,128}$/;
const isTerminalProtocol = (value: unknown): value is TerminalProtocol => value === "ssh" || value === "kubernetes";
const onlyKeys = (value: Record<string, unknown>, keys: readonly string[]) => Object.keys(value).every((key) => keys.includes(key)) && keys.every((key) => Object.hasOwn(value, key));

export function validTerminalAttach(value: unknown, sessionId: string, now = Date.now()): TerminalAttach | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const v = value as Record<string, unknown>;
  if (!onlyKeys(v, ["protocol", "channel", "attach", "attachId", "expiresAt"])) return null;
  if (!isTerminalProtocol(v.protocol) || v.channel !== "terminal" || typeof v.attach !== "string" || !v.attach.startsWith("/") || v.attach.startsWith("//") || typeof v.attachId !== "string" || !opaqueId.test(v.attachId)) return null;
  if (typeof v.expiresAt !== "string" || !Number.isFinite(Date.parse(v.expiresAt)) || Date.parse(v.expiresAt) <= now) return null;
  let url: URL;
  try { url = new URL(v.attach, window.location.origin); } catch { return null; }
  if (url.origin !== window.location.origin || url.search || url.hash || url.username || url.password) return null;
  if (url.pathname !== `/sessions/${encodeURIComponent(sessionId)}/terminal`) return null;
  return { protocol: v.protocol, attach: url.pathname, attachId: v.attachId, expiresAt: v.expiresAt };
}

export function validTerminalAttachTicket(value: unknown, { attachId, protocol }: Pick<TerminalAttach, "attachId" | "protocol">, now = Date.now()): TerminalAttachTicket | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const v = value as Record<string, unknown>;
  if (!onlyKeys(v, ["ticket", "attachId", "protocol", "channel", "expiresAt"])) return null;
  if (v.protocol !== protocol || v.channel !== "terminal" || v.attachId !== attachId) return null;
  if (typeof v.ticket !== "string" || !ticketPattern.test(v.ticket)) return null;
  if (typeof v.expiresAt !== "string" || !Number.isFinite(Date.parse(v.expiresAt))) return null;
  const expiry = Date.parse(v.expiresAt);
  if (expiry <= now || expiry > now + 30_000) return null;
  return { ticket: v.ticket, attachId, protocol, channel: "terminal", expiresAt: v.expiresAt };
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

export function validTerminalAttachAck(data: unknown, { attachId, protocol }: Pick<TerminalAttach, "attachId" | "protocol">): boolean {
  if (typeof data !== "string" || data.length > 512) return false;
  try {
    const value: unknown = JSON.parse(data);
    if (!value || typeof value !== "object" || Array.isArray(value)) return false;
    const v = value as Record<string, unknown>;
    return onlyKeys(v, ["type", "protocol", "channel", "attachId"]) && v.type === "attached" && v.protocol === protocol && v.channel === "terminal" && v.attachId === attachId;
  } catch { return false; }
}

/** The pods the proxy offers before it opens anything (ADR-0238 §8), as pkg/terminalstream bounds them. */
export interface PodOffer {
  pods: string[];
  // The selection has more pods than these.
  cut: boolean;
}

const MAX_PODS = 100;
const podName = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/;

export function validPodOffer(data: unknown, { protocol }: Pick<TerminalAttach, "protocol">): PodOffer | null {
  if (protocol !== "kubernetes" || typeof data !== "string" || data.length > 32 * 1024) return null;
  try {
    const value: unknown = JSON.parse(data);
    if (!value || typeof value !== "object" || Array.isArray(value)) return null;
    const v = value as Record<string, unknown>;
    if (!onlyKeys(v, ["type", "protocol", "channel", "pods", "cut"]) || v.type !== "choose-pod" || v.protocol !== protocol || v.channel !== "terminal" || typeof v.cut !== "boolean") return null;
    if (!Array.isArray(v.pods) || v.pods.length === 0 || v.pods.length > MAX_PODS || new Set(v.pods).size !== v.pods.length) return null;
    if (!v.pods.every((name) => typeof name === "string" && name.length <= 253 && podName.test(name))) return null;
    return { pods: v.pods as string[], cut: v.cut };
  } catch { return null; }
}

export const podChoice = (pod: string): string => JSON.stringify({ type: "choose-pod", pod });

// One binary frame of a terminal, as the Gateway bounds it (pkg/terminalstream, MaxFrameBytes).
export const MAX_FRAME_BYTES = 64 * 1024;

/**
 * The frames of one input, in order. The Gateway closes the attach on a frame that is too long or
 * that is not UTF-8 on its own: a long paste is cut between two characters, never inside one.
 */
export function terminalInputFrames(data: string): Uint8Array<ArrayBuffer>[] {
  const bytes = new TextEncoder().encode(data);
  const frames: Uint8Array<ArrayBuffer>[] = [];
  for (let start = 0; start < bytes.length;) {
    let end = Math.min(start + MAX_FRAME_BYTES, bytes.length);
    while (end < bytes.length && (bytes[end] & 0xc0) === 0x80) end -= 1;
    frames.push(bytes.slice(start, end));
    start = end;
  }
  return frames;
}

/**
 * A pasted text is confirmed when it could run something by itself: a line break, or any other
 * control character than a tab (ADR-0201). Ctrl-O or an escape sequence runs as well as Enter does.
 */
export function pasteNeedsConfirmation(value: string): boolean {
  return /[\u0000-\u0008\u000a-\u001f\u007f-\u009f]/u.test(value);
}

export const PASTE_PREVIEW_CHARS = 2000;

/** What the person reads before confirming: no character of the paste is invisible or reorders it. */
export function pastePreview(value: string): { text: string; lines: number; cut: boolean } {
  const normalized = value.replace(/\r\n?/g, "\n");
  const chars = [...normalized];
  const shown = chars.slice(0, PASTE_PREVIEW_CHARS).map((char) => {
    const code = char.codePointAt(0)!;
    if (char === "\n" || char === "\t") return char;
    if (code < 0x20) return String.fromCodePoint(0x2400 + code);
    if (code === 0x7f) return "\u2421";
    return /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(char) ? `<U+${code.toString(16).toUpperCase().padStart(4, "0")}>` : char;
  }).join("");
  return { text: shown, lines: normalized.replace(/\n$/, "").split("\n").length, cut: chars.length > PASTE_PREVIEW_CHARS };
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
        for (const frame of terminalInputFrames(data)) socket.send(frame);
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
