import { afterEach, describe, expect, it, vi } from "vitest";
import { SFTPClient, validSFTPAttach, validSFTPAttachAck, validSFTPAttachTicket, sftpWebSocketURL } from "./sftp";

const attachId = "a".repeat(32);
const future = new Date(Date.now() + 10_000).toISOString();
const u32 = (n: number) => { const b = new Uint8Array(4); new DataView(b.buffer).setUint32(0, n); return b; };
const u64 = (n: number) => { const b = new Uint8Array(8); const v = new DataView(b.buffer); v.setUint32(0, Math.floor(n / 0x1_0000_0000)); v.setUint32(4, n >>> 0); return b; };
const str = (s: string) => { const b = new TextEncoder().encode(s); return join(u32(b.length), b); };
const join = (...parts: Uint8Array[]) => { const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0)); let offset = 0; for (const p of parts) { out.set(p, offset); offset += p.length; } return out; };
const packet = (type: number, payload: Uint8Array) => { const body = join(new Uint8Array([type]), payload); return join(u32(body.length), body); };

class FakeSocket extends EventTarget {
  readyState: number = WebSocket.OPEN;
  binaryType: BinaryType = "arraybuffer";
  protocol = "openbastion.sftp.v1";
  sent: Uint8Array[] = [];
  send(data: string | ArrayBufferLike | Blob | ArrayBufferView) {
    if (typeof data === "string") return;
    if (data instanceof Blob) throw new Error("unexpected blob");
    if (data instanceof ArrayBuffer) this.sent.push(new Uint8Array(data));
    else if (ArrayBuffer.isView(data)) this.sent.push(new Uint8Array(data.buffer, data.byteOffset, data.byteLength));
  }
  close() { this.readyState = WebSocket.CLOSED; this.dispatchEvent(new Event("close")); }
  emit(data: Uint8Array) { this.dispatchEvent(new MessageEvent("message", { data: data.slice().buffer })); }
  async waitForSent(count: number): Promise<void> {
    for (let i = 0; i < 20 && this.sent.length < count; i++) await new Promise((resolve) => setTimeout(resolve, 0));
    if (this.sent.length < count) throw new Error("client did not send the expected SFTP request");
  }
  lastBytes(): Uint8Array { return this.sent.at(-1)!; }
  lastRequest(): { type: number; id: number } {
    const bytes = this.sent.at(-1)!;
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    return { type: bytes[4], id: view.getUint32(5) };
  }
}

const status = (id: number, code: number) => packet(101, join(u32(id), u32(code), str(code === 1 ? "EOF" : "OK"), str("")));
const readU32 = (bytes: Uint8Array, offset: number) => new DataView(bytes.buffer, bytes.byteOffset + offset, 4).getUint32(0);
const readU64 = (bytes: Uint8Array, offset: number) => readU32(bytes, offset) * 0x1_0000_0000 + readU32(bytes, offset + 4);
const readString = (bytes: Uint8Array, offset: number) => {
  const length = readU32(bytes, offset);
  return { length, value: new TextDecoder().decode(bytes.slice(offset + 4, offset + 4 + length)), next: offset + 4 + length };
};

describe("ADR-0202 browser SFTP contract", () => {
  it("accepts only the same-origin SFTP path for the requested session", () => {
    expect(validSFTPAttach({ protocol: "ssh", channel: "sftp", attach: "/sessions/s-1/sftp", attachId, expiresAt: future, browserSftpPolicy: { uploadEnabled: true, downloadEnabled: false } }, "s-1")).not.toBeNull();
    expect(validSFTPAttach({ protocol: "ssh", channel: "terminal", attach: "/sessions/s-1/sftp", attachId, expiresAt: future, browserSftpPolicy: { uploadEnabled: true, downloadEnabled: false } }, "s-1")).toBeNull();
    expect(validSFTPAttach({ protocol: "ssh", channel: "sftp", attach: "https://evil.example/sessions/s-1/sftp", attachId, expiresAt: future, browserSftpPolicy: { uploadEnabled: true, downloadEnabled: false } }, "s-1")).toBeNull();
    expect(validSFTPAttach({ protocol: "ssh", channel: "sftp", attach: "/sessions/s-2/sftp", attachId, expiresAt: future, browserSftpPolicy: { uploadEnabled: true, downloadEnabled: false } }, "s-1")).toBeNull();
    expect(validSFTPAttach({ protocol: "ssh", channel: "sftp", attach: "/sessions/s-1/sftp?ticket=secret", attachId, expiresAt: future, browserSftpPolicy: { uploadEnabled: true, downloadEnabled: false } }, "s-1")).toBeNull();
    expect(validSFTPAttach({ protocol: "ssh", channel: "sftp", attach: "/sessions/s-1/sftp", attachId, expiresAt: future, browserSftpPolicy: { uploadEnabled: false, downloadEnabled: false } }, "s-1")).toBeNull();
    expect(validSFTPAttach({ protocol: "ssh", channel: "sftp", attach: "/sessions/s-1/sftp", attachId, expiresAt: future, browserSftpPolicy: { uploadEnabled: "yes", downloadEnabled: false } }, "s-1")).toBeNull();
  });

  it("binds a short-lived attach ticket to the exact SFTP attach id and channel", () => {
    const ticket = "T".repeat(43);
    expect(validSFTPAttachTicket({ ticket, attachId, protocol: "ssh", channel: "sftp", expiresAt: future }, attachId)).not.toBeNull();
    expect(validSFTPAttachTicket({ ticket, attachId, protocol: "ssh", channel: "terminal", expiresAt: future }, attachId)).toBeNull();
    expect(validSFTPAttachTicket({ ticket, attachId: "b".repeat(32), protocol: "ssh", channel: "sftp", expiresAt: future }, attachId)).toBeNull();
    expect(validSFTPAttachTicket({ ticket, attachId, protocol: "ssh", channel: "sftp", expiresAt: new Date(Date.now() + 60_000).toISOString() }, attachId)).toBeNull();
  });

  it("requires the matching positive acknowledgement", () => {
    expect(validSFTPAttachAck(JSON.stringify({ type: "attached", protocol: "ssh", channel: "sftp", attachId }), attachId)).toBe(true);
    expect(validSFTPAttachAck(JSON.stringify({ type: "attached", protocol: "ssh", channel: "terminal", attachId }), attachId)).toBe(false);
    expect(validSFTPAttachAck(JSON.stringify({ type: "attached", protocol: "ssh", channel: "sftp", attachId, ticket: "secret" }), attachId)).toBe(false);
  });

  it("creates a same-origin WebSocket URL and rejects query credentials", () => {
    expect(sftpWebSocketURL("/sessions/s-1/sftp")).toMatch(/^ws:\/\//);
    expect(sftpWebSocketURL("https://evil.example/sftp")).toBeNull();
    expect(sftpWebSocketURL("/sessions/s-1/sftp?ticket=secret")).toBeNull();
  });

  it("refuses paths larger than the Audit Service detail bound before sending SFTP requests", async () => {
    const socket = new FakeSocket();
    const client = new SFTPClient(socket as unknown as WebSocket);
    const init = client.init(); socket.emit(packet(2, u32(3))); await init;
    await expect(client.list("x".repeat(257))).rejects.toThrow("invalid path");
    expect(socket.sent).toHaveLength(1); // INIT only.
    await client.close();
  });

  it("interrupts an active request without sending a concurrent CLOSE", async () => {
    const socket = new FakeSocket();
    const client = new SFTPClient(socket as unknown as WebSocket);
    const init = client.init();
    socket.emit(packet(2, u32(3)));
    await init;
    const listing = client.list(".");
    await socket.waitForSent(2);
    expect(socket.lastRequest().type).toBe(11);
    await client.close();
    await expect(listing).rejects.toThrow();
    expect(socket.sent).toHaveLength(2); // INIT + OPENDIR only; no out-of-order CLOSE.
    expect(socket.readyState).toBe(WebSocket.CLOSED);
  });

  it("uploads sequential 32 KiB chunks and waits for each target acknowledgement", async () => {
    const socket = new FakeSocket();
    const client = new SFTPClient(socket as unknown as WebSocket);
    const init = client.init(); socket.emit(packet(2, u32(3))); await init;
    const file = new File([new Uint8Array(40_000).fill(7)], "upload.bin");
    const upload = client.upload("upload.bin", file);
    await socket.waitForSent(2);
    const open = socket.lastRequest(); expect(open.type).toBe(3);
    expect(readU32(socket.lastBytes(), readString(socket.lastBytes(), 9).next)).toBe(0x2 | 0x8 | 0x10); // write, create, truncate
    socket.emit(packet(102, join(u32(open.id), str("write-handle"))));
    await socket.waitForSent(3);
    const first = socket.lastBytes(); const write1 = socket.lastRequest();
    expect(write1.type).toBe(6);
    const handle1 = readString(first, 9);
    expect(handle1.value).toBe("write-handle");
    expect(readU64(first, handle1.next)).toBe(0);
    const data1 = readString(first, handle1.next + 8);
    expect(data1.length).toBe(32 * 1024);
    socket.emit(status(write1.id, 0));
    await socket.waitForSent(4);
    const second = socket.lastBytes(); const write2 = socket.lastRequest();
    const handle2 = readString(second, 9);
    expect(write2.type).toBe(6);
    expect(readU64(second, handle2.next)).toBe(32 * 1024);
    expect(readString(second, handle2.next + 8).length).toBe(40_000 - 32 * 1024);
    socket.emit(status(write2.id, 0));
    await socket.waitForSent(5);
    const close = socket.lastRequest(); expect(close.type).toBe(4);
    socket.emit(status(close.id, 0));
    await expect(upload).resolves.toBeUndefined();
    await client.close();
  });

  it("downloads binary data until EOF", async () => {
    const socket = new FakeSocket();
    const client = new SFTPClient(socket as unknown as WebSocket);
    const init = client.init(); socket.emit(packet(2, u32(3))); await init;
    const download = client.download("download.bin", null);
    await socket.waitForSent(2);
    const open = socket.lastRequest(); expect(open.type).toBe(3);
    socket.emit(packet(102, join(u32(open.id), str("read-handle"))));
    await socket.waitForSent(3);
    const read = socket.lastRequest(); expect(read.type).toBe(5);
    socket.emit(packet(103, join(u32(read.id), str("abc"))));
    await socket.waitForSent(4);
    const eof = socket.lastRequest(); expect(eof.type).toBe(5);
    socket.emit(status(eof.id, 1));
    await socket.waitForSent(5);
    const close = socket.lastRequest(); expect(close.type).toBe(4);
    socket.emit(status(close.id, 0));
    await expect(download).resolves.toEqual(new Uint8Array([97, 98, 99]));
    await client.close();
  });

  it("does not mistake STATUS OK for EOF on a READ request", async () => {
    const socket = new FakeSocket();
    const client = new SFTPClient(socket as unknown as WebSocket);
    const init = client.init(); socket.emit(packet(2, u32(3))); await init;
    const download = client.download("file.bin", null);
    await socket.waitForSent(2);
    const open = socket.lastRequest(); socket.emit(packet(102, join(u32(open.id), str("read-handle"))));
    await socket.waitForSent(3);
    const read = socket.lastRequest(); expect(read.type).toBe(5);
    socket.emit(status(read.id, 0));
    await socket.waitForSent(4);
    const close = socket.lastRequest(); expect(close.type).toBe(4);
    socket.emit(status(close.id, 0));
    await expect(download).rejects.toThrow("unexpected SFTP status response");
    await client.close();
  });

  it("negotiates SFTP v3 and lists bounded directory entries", async () => {
    const socket = new FakeSocket();
    const client = new SFTPClient(socket as unknown as WebSocket);
    const init = client.init();
    expect(socket.sent[0][4]).toBe(1);
    expect(new DataView(socket.sent[0].buffer).getUint32(5)).toBe(3);
    socket.emit(packet(2, u32(3)));
    await init;

    const listing = client.list(".");
    await Promise.resolve();
    const open = socket.lastRequest();
    expect(open.type).toBe(11);
    socket.emit(packet(102, join(u32(open.id), str("dir-handle"))));
    await socket.waitForSent(3);

    const read = socket.lastRequest();
    expect(read.type).toBe(12);
    const attrs = join(u32(0x1 | 0x4), u64(123), u32(0x8000 | 0o640));
    socket.emit(packet(104, join(u32(read.id), u32(1), str("report.txt"), str("untrusted longname"), attrs)));
    await socket.waitForSent(4);

    const eof = socket.lastRequest();
    expect(eof.type).toBe(12);
    socket.emit(status(eof.id, 1));
    await socket.waitForSent(5);

    const close = socket.lastRequest();
    expect(close.type).toBe(4);
    socket.emit(status(close.id, 0));
    await expect(listing).resolves.toEqual([{ name: "report.txt", path: "report.txt", kind: "file", size: 123 }]);
    await client.close();
  });
});

describe("ADR-0247 a transfer that waits for the audit", () => {
  afterEach(() => { vi.useRealTimers(); });

  async function waiting() {
    vi.useFakeTimers();
    const socket = new FakeSocket();
    const said: boolean[] = [];
    const client = new SFTPClient(socket as unknown as WebSocket, (value) => said.push(value));
    const init = client.init(); socket.emit(packet(2, u32(3))); await init;
    const upload = client.upload("upload.bin", new File([], "upload.bin"));
    const ended = upload.then(() => "done", (error: Error) => error.message);
    return { socket, said, client, ended };
  }

  it("says so after two seconds, and takes the answer that comes after 30", async () => {
    const { socket, said, ended } = await waiting();
    await vi.advanceTimersByTimeAsync(1_900);
    expect(said).toEqual([]);
    await vi.advanceTimersByTimeAsync(200);
    expect(said).toEqual([true]);
    await vi.advanceTimersByTimeAsync(31_000);
    socket.emit(packet(102, join(u32(socket.lastRequest().id), str("handle"))));
    await vi.advanceTimersByTimeAsync(0);
    expect(said).toEqual([true, false]);
    expect(socket.lastRequest().type).toBe(4);
    socket.emit(status(socket.lastRequest().id, 0));
    await vi.advanceTimersByTimeAsync(0);
    expect(await ended).toBe("done");
    expect(said).toEqual([true, false]);
  });

  it("gives up after 40 seconds, or as soon as it is closed", async () => {
    const late = await waiting();
    await vi.advanceTimersByTimeAsync(40_100);
    expect(await late.ended).toBe("SFTP response timed out");
    const left = await waiting();
    await vi.advanceTimersByTimeAsync(3_000);
    await left.client.close();
    await vi.advanceTimersByTimeAsync(0);
    expect(await left.ended).toBe("SFTP connection closed");
    expect(left.socket.readyState).toBe(WebSocket.CLOSED);
    expect(left.said).toEqual([true, false]);
  });
});
