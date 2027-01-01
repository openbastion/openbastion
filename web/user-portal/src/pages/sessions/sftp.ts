/** Minimal SFTP v3 client for the ADR-0202 browser channel. No SSH credentials or file contents are persisted. */

export const SFTP_BROWSER_SUBPROTOCOL = "openbastion.sftp.v1";
export const SFTP_MAX_FRAME_BYTES = 64 * 1024;
export const SFTP_MAX_PACKET_BYTES = 1024 * 1024;
export const SFTP_MAX_FILE_BYTES = 100 * 1024 * 1024;
export const SFTP_MAX_DIRECTORY_ENTRIES = 1000;
const READ_CHUNK_BYTES = 32 * 1024;
/** Longer than the 30 seconds the proxy waits for the audit: shorter, it would make that wait useless (ADR-0247). */
const REQUEST_TIMEOUT_MS = 40_000;
const WAITING_NOTICE_MS = 2_000;

export interface SFTPEntry {
  name: string;
  path: string;
  kind: "file" | "directory" | "other";
  size: number | null;
}

export interface BrowserSFTPPolicy {
  uploadEnabled: boolean;
  downloadEnabled: boolean;
}

export interface SFTPAttach {
  protocol: "ssh";
  channel: "sftp";
  attach: string;
  attachId: string;
  expiresAt: string;
  browserSftpPolicy: BrowserSFTPPolicy;
}

export interface SFTPAttachTicket {
  ticket: string;
  attachId: string;
  protocol: "ssh";
  channel: "sftp";
  expiresAt: string;
}

const opaqueId = /^[A-Za-z0-9_-]{32,64}$/;
const ticketPattern = /^[A-Za-z0-9_-]{43,128}$/;
const utf8 = new TextDecoder("utf-8", { fatal: true });
const encoder = new TextEncoder();

const onlyKeys = (value: Record<string, unknown>, keys: readonly string[]) => Object.keys(value).every((key) => keys.includes(key)) && keys.every((key) => Object.hasOwn(value, key));

export function validSFTPAttach(value: unknown, sessionId: string, now = Date.now()): SFTPAttach | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const v = value as Record<string, unknown>;
  if (!onlyKeys(v, ["protocol", "channel", "attach", "attachId", "expiresAt", "browserSftpPolicy"])) return null;
  if (v.protocol !== "ssh" || v.channel !== "sftp" || typeof v.attach !== "string" || !v.attach.startsWith("/") || v.attach.startsWith("//") || typeof v.attachId !== "string" || !opaqueId.test(v.attachId)) return null;
  if (!v.browserSftpPolicy || typeof v.browserSftpPolicy !== "object" || Array.isArray(v.browserSftpPolicy)) return null;
  const policy = v.browserSftpPolicy as Record<string, unknown>;
  if (!onlyKeys(policy, ["uploadEnabled", "downloadEnabled"]) || typeof policy.uploadEnabled !== "boolean" || typeof policy.downloadEnabled !== "boolean" || (!policy.uploadEnabled && !policy.downloadEnabled)) return null;
  if (typeof v.expiresAt !== "string" || !Number.isFinite(Date.parse(v.expiresAt)) || Date.parse(v.expiresAt) <= now) return null;
  try {
    const url = new URL(v.attach, window.location.origin);
    if (url.origin !== window.location.origin || url.search || url.hash || url.username || url.password || url.pathname !== `/sessions/${encodeURIComponent(sessionId)}/sftp`) return null;
    return { protocol: "ssh", channel: "sftp", attach: url.pathname, attachId: v.attachId, expiresAt: v.expiresAt, browserSftpPolicy: { uploadEnabled: policy.uploadEnabled, downloadEnabled: policy.downloadEnabled } };
  } catch { return null; }
}

export function validSFTPAttachTicket(value: unknown, attachId: string, now = Date.now()): SFTPAttachTicket | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const v = value as Record<string, unknown>;
  if (!onlyKeys(v, ["ticket", "attachId", "protocol", "channel", "expiresAt"])) return null;
  if (v.protocol !== "ssh" || v.channel !== "sftp" || v.attachId !== attachId || typeof v.ticket !== "string" || !ticketPattern.test(v.ticket)) return null;
  if (typeof v.expiresAt !== "string" || !Number.isFinite(Date.parse(v.expiresAt))) return null;
  const expires = Date.parse(v.expiresAt);
  if (expires <= now || expires > now + 30_000) return null;
  return { ticket: v.ticket, attachId, protocol: "ssh", channel: "sftp", expiresAt: v.expiresAt };
}

export function validSFTPAttachAck(data: unknown, attachId: string): boolean {
  if (typeof data !== "string" || data.length > 512) return false;
  try {
    const v: unknown = JSON.parse(data);
    if (!v || typeof v !== "object" || Array.isArray(v)) return false;
    const a = v as Record<string, unknown>;
    return onlyKeys(a, ["type", "protocol", "channel", "attachId"]) && a.type === "attached" && a.protocol === "ssh" && a.channel === "sftp" && a.attachId === attachId;
  } catch { return false; }
}

export function sftpWebSocketURL(path: string): string | null {
  if (!path.startsWith("/") || path.startsWith("//")) return null;
  try {
    const url = new URL(path, window.location.origin);
    if (url.origin !== window.location.origin || url.search || url.hash || url.username || url.password) return null;
    if (url.protocol !== "http:" && url.protocol !== "https:") return null;
    url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
    return url.toString();
  } catch { return null; }
}

function u32(value: number): Uint8Array {
  const out = new Uint8Array(4);
  new DataView(out.buffer).setUint32(0, value);
  return out;
}
function u64(value: number): Uint8Array {
  if (!Number.isSafeInteger(value) || value < 0) throw new Error("invalid offset");
  const out = new Uint8Array(8);
  const view = new DataView(out.buffer);
  view.setUint32(0, Math.floor(value / 0x1_0000_0000));
  view.setUint32(4, value >>> 0);
  return out;
}
function str(value: string): Uint8Array {
  const bytes = encoder.encode(value);
  return concat(u32(bytes.length), bytes);
}
function concat(...parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((sum, part) => sum + part.length, 0));
  let offset = 0;
  for (const part of parts) { out.set(part, offset); offset += part.length; }
  return out;
}

class PacketReader {
  private offset = 0;
  constructor(private readonly data: Uint8Array) {}
  u32(): number {
    if (this.offset + 4 > this.data.length) throw new Error("malformed SFTP response");
    const value = new DataView(this.data.buffer, this.data.byteOffset + this.offset, 4).getUint32(0);
    this.offset += 4;
    return value;
  }
  u64(): number {
    const hi = this.u32(); const lo = this.u32();
    const value = hi * 0x1_0000_0000 + lo;
    if (!Number.isSafeInteger(value)) throw new Error("unsupported file size");
    return value;
  }
  bytes(): Uint8Array {
    const length = this.u32();
    if (length > SFTP_MAX_PACKET_BYTES || this.offset + length > this.data.length) throw new Error("malformed SFTP response");
    const value = this.data.slice(this.offset, this.offset + length);
    this.offset += length;
    return value;
  }
  string(): string { return utf8.decode(this.bytes()); }
  skip(length: number): void {
    if (length < 0 || this.offset + length > this.data.length) throw new Error("malformed SFTP attributes");
    this.offset += length;
  }
  get remaining(): number { return this.data.length - this.offset; }
}

function readAttributes(reader: PacketReader): { size: number | null; kind: SFTPEntry["kind"] } {
  const flags = reader.u32();
  if ((flags & 0x7ffffff0) !== 0) throw new Error("unsupported SFTP attribute flags");
  let size: number | null = null;
  if (flags & 0x1) size = reader.u64();
  if (flags & 0x2) reader.skip(8); // uid + gid
  let kind: SFTPEntry["kind"] = "other";
  if (flags & 0x4) {
    const mode = reader.u32() & 0xf000;
    if (mode === 0x8000) kind = "file";
    else if (mode === 0x4000) kind = "directory";
  }
  if (flags & 0x8) reader.skip(8); // atime + mtime
  if (flags & 0x80000000) {
    const count = reader.u32();
    if (count > 32) throw new Error("too many SFTP extended attributes");
    for (let i = 0; i < count; i++) { reader.bytes(); reader.bytes(); }
  }
  return { size, kind };
}

function safeName(name: string): boolean {
  return name !== "" && name !== "." && name !== ".." && !/[\\/\x00-\x1f\x7f\p{Cf}]/u.test(name) && name.length <= 255;
}
function safeRelativePath(value: string): boolean {
  return value === "." || (value.length > 0 && encoder.encode(value).length <= 256 && !value.startsWith("/") && !value.includes("\\") && !/[\x00-\x1f\x7f\p{Cf}]/u.test(value) && value.split("/").every((part) => part !== "" && part !== "." && part !== ".."));
}
function childPath(parent: string, name: string): string {
  if (!safeName(name)) throw new Error("invalid filename returned by SFTP server");
  const path = parent === "." ? name : `${parent}/${name}`;
  if (!safeRelativePath(path)) throw new Error("invalid path");
  return path;
}

export class SFTPClient {
  private buffer: Uint8Array<ArrayBufferLike> = new Uint8Array(0);
  private waiters: Array<() => void> = [];
  private failure: Error | null = null;
  private nextId = 1;
  private readonly handles = new Set<string>();
  private closed = false;
  private closing = false;
  private operationActive = false;
  private readonly onMessage = (event: MessageEvent) => {
    if (!(event.data instanceof ArrayBuffer)) { this.fail(new Error("invalid SFTP frame")); return; }
    const bytes = new Uint8Array(event.data);
    if (bytes.length === 0 || bytes.length > SFTP_MAX_FRAME_BYTES || this.buffer.length + bytes.length > SFTP_MAX_PACKET_BYTES * 2) { this.fail(new Error("SFTP frame limit exceeded")); return; }
    this.buffer = concat(this.buffer, bytes);
    this.wake();
  };
  private readonly onClose = () => this.fail(new Error("SFTP connection closed"));
  private readonly onError = () => this.fail(new Error("SFTP connection failed"));

  /** onWaiting says whether an answer has been awaited for more than two seconds. */
  constructor(private readonly socket: WebSocket, private readonly onWaiting: (waiting: boolean) => void = () => undefined) {
    socket.binaryType = "arraybuffer";
    socket.addEventListener("message", this.onMessage);
    socket.addEventListener("close", this.onClose);
    socket.addEventListener("error", this.onError);
  }

  private wake(): void { const waiters = this.waiters.splice(0); waiters.forEach((wake) => wake()); }
  private fail(error: Error): void { if (!this.failure) this.failure = error; this.wake(); }
  private async waitForData(): Promise<void> {
    if (this.failure) throw this.failure;
    let told = false;
    const notice = window.setTimeout(() => { told = true; this.onWaiting(true); }, WAITING_NOTICE_MS);
    await new Promise<void>((resolve, reject) => {
      const timer = window.setTimeout(() => { this.waiters = this.waiters.filter((wake) => wake !== done); reject(new Error("SFTP response timed out")); }, REQUEST_TIMEOUT_MS);
      const done = () => { window.clearTimeout(timer); resolve(); };
      this.waiters.push(done);
    }).finally(() => { window.clearTimeout(notice); if (told) this.onWaiting(false); });
    if (this.failure) throw this.failure;
  }
  private async readPacket(): Promise<Uint8Array> {
    for (;;) {
      if (this.failure) throw this.failure;
      if (this.buffer.length >= 4) {
        const length = new DataView(this.buffer.buffer, this.buffer.byteOffset, 4).getUint32(0);
        if (length < 1 || length > SFTP_MAX_PACKET_BYTES) throw new Error("invalid SFTP packet length");
        if (this.buffer.length >= length + 4) {
          const packet = this.buffer.slice(4, length + 4);
          this.buffer = this.buffer.slice(length + 4);
          return packet;
        }
      }
      await this.waitForData();
    }
  }
  private sendBytes(bytes: Uint8Array): void {
    if (this.closed || this.socket.readyState !== WebSocket.OPEN) throw new Error("SFTP connection is not open");
    for (let offset = 0; offset < bytes.length; offset += SFTP_MAX_FRAME_BYTES) {
      this.socket.send(bytes.slice(offset, Math.min(offset + SFTP_MAX_FRAME_BYTES, bytes.length)));
    }
  }
  private sendPacket(type: number, payload: Uint8Array): void {
    const body = concat(new Uint8Array([type]), payload);
    if (body.length > SFTP_MAX_PACKET_BYTES) throw new Error("SFTP packet is too large");
    this.sendBytes(concat(u32(body.length), body));
  }
  private async response(id: number, allowed: readonly number[], eofAllowed = false): Promise<{ type: number; reader: PacketReader }> {
    for (;;) {
      const packet = await this.readPacket();
      const type = packet[0];
      const reader = new PacketReader(packet.slice(1));
      if (type === 2) throw new Error("unexpected SFTP version response");
      const responseId = reader.u32();
      if (responseId !== id) throw new Error("out-of-order SFTP response");
      if (type === 101) {
        const code = reader.u32();
        reader.string(); // status message
        reader.string(); // language
        if (code === 1 && eofAllowed) return { type, reader };
        if (code !== 0) throw new Error(code === 2 ? "file or directory not found" : code === 3 ? "permission denied" : "SFTP operation failed");
        if (!allowed.includes(101)) throw new Error("unexpected SFTP status response");
        return { type, reader };
      }
      if (!allowed.includes(type)) throw new Error("unexpected SFTP response type");
      return { type, reader };
    }
  }
  private async request(type: number, payload: Uint8Array, allowed: readonly number[], eofAllowed = false): Promise<{ type: number; reader: PacketReader }> {
    const id = this.nextId++;
    if (this.nextId > 0xffff_ffff) this.nextId = 1;
    this.sendPacket(type, concat(u32(id), payload));
    return this.response(id, allowed, eofAllowed);
  }

  async init(): Promise<void> {
    this.sendPacket(1, u32(3));
    const packet = await this.readPacket();
    if (packet[0] !== 2) throw new Error("SSH Proxy did not negotiate SFTP v3");
    const reader = new PacketReader(packet.slice(1));
    if (reader.u32() !== 3) throw new Error("SFTP v3 is required");
  }

  async list(path: string): Promise<SFTPEntry[]> {
    this.beginOperation();
    try {
      if (!safeRelativePath(path)) throw new Error("invalid path");
      const opened = await this.request(11, str(path), [102]);
      const handle = opened.reader.string();
      this.handles.add(handle);
      const entries: SFTPEntry[] = [];
      try {
        for (;;) {
          const result = await this.request(12, str(handle), [104], true);
          if (result.type === 101) break;
          const count = result.reader.u32();
          if (count === 0) throw new Error("empty SFTP directory page");
          if (count > SFTP_MAX_DIRECTORY_ENTRIES || entries.length + count > SFTP_MAX_DIRECTORY_ENTRIES) throw new Error("directory entry limit exceeded");
          for (let i = 0; i < count; i++) {
            const name = result.reader.string();
            result.reader.string(); // longname is display-only and not trusted
            const attrs = readAttributes(result.reader);
            if (name === "." || name === "..") continue;
            if (!safeName(name)) throw new Error("invalid directory entry name");
            const entryPath = childPath(path, name);
            if (!safeRelativePath(entryPath)) throw new Error("directory entry path exceeds the audit limit");
            entries.push({ name, path: entryPath, kind: attrs.kind, size: attrs.size });
          }
        }
      } finally { await this.closeHandle(handle); }
      return entries.sort((a, b) => a.kind === b.kind ? a.name.localeCompare(b.name) : a.kind === "directory" ? -1 : 1);
    } finally { this.endOperation(); }
  }

  async download(path: string, expectedSize: number | null): Promise<Uint8Array> {
    this.beginOperation();
    try {
      if (!safeRelativePath(path)) throw new Error("invalid path");
      if (expectedSize !== null && (!Number.isSafeInteger(expectedSize) || expectedSize < 0 || expectedSize > SFTP_MAX_FILE_BYTES)) throw new Error("file size limit exceeded");
      const opened = await this.request(3, concat(str(path), u32(1), u32(0)), [102]);
      const handle = opened.reader.string();
      this.handles.add(handle);
      const chunks: Uint8Array[] = [];
      let offset = 0;
      try {
        for (;;) {
          const requested = expectedSize === null ? READ_CHUNK_BYTES : Math.min(READ_CHUNK_BYTES, expectedSize - offset);
          if (expectedSize !== null && requested === 0) break;
          const result = await this.request(5, concat(str(handle), u64(offset), u32(requested)), [103], true);
          if (result.type === 101) break;
          const data = result.reader.bytes();
          if (data.length === 0 || offset + data.length > SFTP_MAX_FILE_BYTES || (expectedSize !== null && offset + data.length > expectedSize)) throw new Error("invalid download size");
          chunks.push(data);
          offset += data.length;
        }
        if (expectedSize !== null && offset !== expectedSize) throw new Error("download size did not match the directory entry");
      } finally { await this.closeHandle(handle); }
      return concat(...chunks);
    } finally { this.endOperation(); }
  }

  async upload(path: string, file: File): Promise<void> {
    this.beginOperation();
    try {
      if (!safeRelativePath(path) || !safeName(path.split("/").at(-1) ?? "")) throw new Error("invalid filename");
      if (file.size > SFTP_MAX_FILE_BYTES) throw new Error("file size limit exceeded");
      // Write, create, truncate: the proxy refuses anything else.
      const opened = await this.request(3, concat(str(path), u32(0x2 | 0x8 | 0x10), u32(0)), [102]);
      const handle = opened.reader.string();
      this.handles.add(handle);
      try {
        for (let offset = 0; offset < file.size; offset += READ_CHUNK_BYTES) {
          const data = new Uint8Array(await file.slice(offset, Math.min(offset + READ_CHUNK_BYTES, file.size)).arrayBuffer());
          await this.request(6, concat(str(handle), u64(offset), strBytes(data)), [101]);
        }
      } finally { await this.closeHandle(handle); }
    } finally { this.endOperation(); }
  }

  private beginOperation(): void {
    if (this.closed || this.closing || this.operationActive) throw new Error("SFTP connection is busy or closed");
    this.operationActive = true;
  }
  private endOperation(): void { this.operationActive = false; }

  private async closeHandle(handle: string): Promise<void> {
    if (!this.handles.has(handle)) return;
    try { await this.request(4, str(handle), [101]); } finally { this.handles.delete(handle); }
  }

  async close(): Promise<void> {
    if (this.closed || this.closing) return;
    // Interrupt an in-flight transfer by closing the channel; sending CLOSE concurrently with
    // READ/WRITE would reorder SFTP request IDs and could hide an incomplete audit result.
    if (this.operationActive) {
      this.closed = true;
      this.finishClose();
      return;
    }
    this.closing = true;
    for (const handle of [...this.handles]) {
      try { await this.closeHandle(handle); } catch { /* The socket is closed immediately below. */ }
    }
    this.closed = true;
    this.finishClose();
  }

  private finishClose(): void {
    this.socket.removeEventListener("message", this.onMessage);
    this.socket.removeEventListener("close", this.onClose);
    this.socket.removeEventListener("error", this.onError);
    this.socket.close(1000, "SFTP explorer closed");
    this.fail(new Error("SFTP connection closed"));
  }
}

function strBytes(value: Uint8Array): Uint8Array { return concat(u32(value.length), value); }

export function downloadAttachment(name: string, bytes: Uint8Array): void {
  const safe = safeName(name) ? name : "download";
  const blob = new Blob([bytes.slice().buffer], { type: "application/octet-stream" });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = safe;
  anchor.rel = "noopener";
  anchor.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 60_000);
}
