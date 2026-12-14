import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, waitFor } from "@testing-library/react";
import { Api } from "../../shared/api";

const mocks = vi.hoisted(() => ({ attaches: [] as unknown[], sockets: [] as FakeSocket[], webFontOptions: [] as boolean[] }));

class FakeSocket {
  static OPEN = 1;
  static CONNECTING = 0;
  static CLOSING = 2;
  static CLOSED = 3;
  readyState = FakeSocket.OPEN;
  binaryType: BinaryType = "blob";
  protocol = "openbastion.terminal.v1";
  sent: unknown[] = [];
  listeners = new Map<string, Set<EventListener>>();
  constructor(public url: string, public requestedProtocol: string) { mocks.sockets.push(this); }
  addEventListener(type: string, listener: EventListenerOrEventListenerObject | null) {
    if (!listener) return;
    const callback: EventListener = typeof listener === "function" ? listener : (event) => listener.handleEvent(event);
    const listeners = this.listeners.get(type) ?? new Set<EventListener>();
    listeners.add(callback); this.listeners.set(type, listeners);
  }
  removeEventListener(type: string, listener: EventListenerOrEventListenerObject | null) {
    if (!listener) return;
    const callback = typeof listener === "function" ? listener : (event: Event) => listener.handleEvent(event);
    this.listeners.get(type)?.delete(callback);
  }
  send(data: unknown) { this.sent.push(data); }
  close() { this.readyState = FakeSocket.CLOSED; this.dispatch("close", { code: 1000 }); }
  dispatch(type: string, event: object = {}) { for (const listener of this.listeners.get(type) ?? []) listener({ type, ...event } as Event); }
  open() { this.dispatch("open"); }
  message(data: unknown) { this.dispatch("message", { data }); }
}

vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80; rows = 24;
    loadAddon(addon: { activate?: (terminal: unknown) => void }) { addon.activate?.(this); }
    open() {} focus() {} dispose() {} resize(cols: number, rows: number) { this.cols = cols; this.rows = rows; }
    onResize() { return { dispose() {} }; }
  },
}));
vi.mock("@xterm/addon-attach", () => ({ AttachAddon: class { constructor(public socket: WebSocket) { mocks.attaches.push(this); } activate() {} dispose() {} } }));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { activate() {} fit() {} dispose() {} } }));
vi.mock("@xterm/addon-search", () => ({ SearchAddon: class { activate() {} dispose() {} findNext() { return false; } findPrevious() { return false; } } }));
vi.mock("@xterm/addon-program-status", () => ({ ProgramStatusAddon: class { activate() {} dispose() {} onChange() { return { dispose() {} }; } } }));
vi.mock("@xterm/addon-web-fonts", () => ({ WebFontsAddon: class { constructor(initialRelayout: boolean) { mocks.webFontOptions.push(initialRelayout); } activate() {} dispose() {} } }));
vi.mock("@xterm/addon-web-links", () => ({ WebLinksAddon: class { activate() {} dispose() {} } }));

import { TerminalView } from "./TerminalView";

function apiFor() {
  const calls: string[] = [];
  const api = new Api(async (path) => {
    calls.push(path);
    if (path.endsWith("/connect")) return new Response(JSON.stringify({ protocol: "ssh", attach: "/sessions/s1/terminal", attachId: "a".repeat(32), expiresAt: new Date(Date.now() + 60_000).toISOString() }));
    if (path.endsWith("/attach-ticket")) return new Response(JSON.stringify({ ticket: "T".repeat(43), attachId: "a".repeat(32), protocol: "ssh", channel: "terminal", expiresAt: new Date(Date.now() + 20_000).toISOString() }));
    return new Response("not found", { status: 404 });
  });
  return { api, calls };
}

beforeEach(() => {
  mocks.attaches = [];
  mocks.sockets = [];
  mocks.webFontOptions = [];
  vi.stubGlobal("WebSocket", FakeSocket);
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

describe("TerminalView WebSocket attach ordering", () => {
  it("does not load AttachAddon until the Gateway acknowledges the one-time ticket", async () => {
    const { api, calls } = apiFor();
    render(<TerminalView api={api} sessionId="s1" onClose={vi.fn()} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    expect(calls).toEqual(["/sessions/s1/connect", "/sessions/s1/attach-ticket"]);
    const socket = mocks.sockets[0];
    expect(socket.url).toBe(`${window.location.origin.replace(/^http/, "ws")}/sessions/s1/terminal`);
    expect(socket.requestedProtocol).toBe("openbastion.terminal.v1");
    expect(mocks.attaches).toHaveLength(0);
    expect(mocks.webFontOptions).toEqual([false]);
    socket.open();
    expect(socket.sent).toEqual([JSON.stringify({ type: "attach", ticket: "T".repeat(43) })]);
    expect(mocks.attaches).toHaveLength(0);
    socket.message(JSON.stringify({ type: "attached", protocol: "ssh", channel: "terminal", attachId: "a".repeat(32) }));
    await waitFor(() => expect(mocks.attaches).toHaveLength(1));
  });

  it("closes on a mismatched acknowledgement without loading AttachAddon", async () => {
    const { api } = apiFor();
    render(<TerminalView api={api} sessionId="s1" onClose={vi.fn()} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    const socket = mocks.sockets[0];
    socket.open();
    socket.message(JSON.stringify({ type: "attached", protocol: "ssh", channel: "terminal", attachId: "b".repeat(32) }));
    await waitFor(() => expect(socket.readyState).toBe(FakeSocket.CLOSED));
    expect(mocks.attaches).toHaveLength(0);
  });
});
