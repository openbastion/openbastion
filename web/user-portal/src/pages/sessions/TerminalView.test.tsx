import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Api } from "../../shared/api";

const mocks = vi.hoisted(() => ({ attaches: [] as unknown[], sockets: [] as FakeSocket[], webFontOptions: [] as boolean[], pastes: [] as string[] }));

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
    paste(value: string) { mocks.pastes.push(value); }
  },
}));
vi.mock("@xterm/addon-attach", () => ({ AttachAddon: class { constructor(public socket: WebSocket) { mocks.attaches.push(this); } activate() {} dispose() {} } }));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { activate() {} fit() {} dispose() {} } }));
vi.mock("@xterm/addon-search", () => ({ SearchAddon: class { activate() {} dispose() {} findNext() { return false; } findPrevious() { return false; } } }));
vi.mock("@xterm/addon-program-status", () => ({ ProgramStatusAddon: class { activate() {} dispose() {} onChange() { return { dispose() {} }; } } }));
vi.mock("@xterm/addon-web-fonts", () => ({ WebFontsAddon: class { constructor(initialRelayout: boolean) { mocks.webFontOptions.push(initialRelayout); } activate() {} dispose() {} } }));
vi.mock("@xterm/addon-web-links", () => ({ WebLinksAddon: class { activate() {} dispose() {} } }));

import { TerminalView } from "./TerminalView";

function apiForSnippets(initialText = "kubectl get pods") {
  const calls: Array<{ method: string; path: string; body?: string }> = [];
  const initial = {
    id: "snp_" + "a".repeat(32),
    title: "Lister les pods",
    text: initialText,
    createdAt: new Date().toISOString(),
    updatedAt: new Date().toISOString(),
  };
  let snippets = [initial];
  const api = new Api(async (path, init) => {
    const method = init?.method ?? "GET";
    calls.push({ method, path, body: init?.body as string | undefined });
    if (path.endsWith("/connect")) return new Response(JSON.stringify({ protocol: "ssh", attach: "/sessions/s1/terminal", attachId: "a".repeat(32), expiresAt: new Date(Date.now() + 60_000).toISOString() }));
    if (path.endsWith("/attach-ticket")) return new Response(JSON.stringify({ ticket: "T".repeat(43), attachId: "a".repeat(32), protocol: "ssh", channel: "terminal", expiresAt: new Date(Date.now() + 20_000).toISOString() }));
    if (path === "/snippets" && method === "GET") return new Response(JSON.stringify({ snippets }));
    if (path === "/snippets" && method === "POST") {
      const input = JSON.parse(String(init?.body));
      const created = { ...input, id: "snp_" + "b".repeat(32), createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() };
      snippets = [...snippets, created];
      return new Response(JSON.stringify(created));
    }
    if (path.startsWith("/snippets/") && method === "PUT") {
      const id = path.slice("/snippets/".length);
      const input = JSON.parse(String(init?.body));
      const updated = snippets.find((item) => item.id === id);
      if (!updated) return new Response("not found", { status: 404 });
      Object.assign(updated, input, { updatedAt: new Date().toISOString() });
      return new Response(JSON.stringify(updated));
    }
    if (path.startsWith("/snippets/") && method === "DELETE") {
      const id = path.slice("/snippets/".length);
      snippets = snippets.filter((item) => item.id !== id);
      return new Response(null, { status: 204 });
    }
    return new Response("not found", { status: 404 });
  });
  api.setToken("test-token");
  return { api, calls, snippets: () => snippets };
}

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
  mocks.pastes = [];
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

describe("TerminalView personal snippets", () => {
  async function readyTerminal(api: Api) {
    render(<TerminalView api={api} sessionId="s1" onClose={vi.fn()} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    const socket = mocks.sockets[0];
    socket.open();
    socket.message(JSON.stringify({ type: "attached", protocol: "ssh", channel: "terminal", attachId: "a".repeat(32) }));
    await waitFor(() => expect(mocks.attaches).toHaveLength(1));
    return socket;
  }

  it("inserts only the single-line text into xterm without adding Enter", async () => {
    const { api, calls } = apiForSnippets();
    await readyTerminal(api);
    fireEvent.click(screen.getByRole("button", { name: "Snippets" }));
    await waitFor(() => expect(calls.some((call) => call.method === "GET" && call.path === "/snippets")).toBe(true));
    fireEvent.click(screen.getByRole("button", { name: "Insérer dans le terminal" }));
    expect(mocks.pastes).toEqual(["kubectl get pods"]);
    expect(mocks.pastes[0]).not.toMatch(/[\r\n]$/);
    expect(calls.every((call) => !call.path.includes("?"))).toBe(true);
  });

  it("opens the snippets beside the terminal, in the same body: the terminal stays in view", async () => {
    const { api } = apiForSnippets();
    await readyTerminal(api);
    const terminal = screen.getByRole("region", { name: "Sortie du terminal SSH" });
    const body = terminal.closest('[data-slot="terminal-body"]') as HTMLElement;
    expect(body).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Snippets" }));
    const panel = await screen.findByRole("complementary", { name: "Bibliothèque de snippets" });
    // Two children: the terminal column, then the panel. CSS puts them side by side when wide.
    expect([...body.children]).toEqual([terminal.parentElement, panel]);
    expect(terminal.parentElement?.getAttribute("data-slot")).toBe("terminal-main");
  });

  it("renders snippet content as inert text, never as HTML", async () => {
    const payload = "<img src=x onerror=alert(1)>";
    const { api } = apiForSnippets(payload);
    await readyTerminal(api);
    fireEvent.click(screen.getByRole("button", { name: "Snippets" }));
    expect(await screen.findByText(payload)).toBeTruthy();
    expect(screen.queryByRole("img")).toBeNull();
  });

  it("refuses multiline and oversized UTF-8 drafts before sending a mutation", async () => {
    const { api, calls } = apiForSnippets();
    await readyTerminal(api);
    fireEvent.click(screen.getByRole("button", { name: "Snippets" }));
    await screen.findByText("Lister les pods");
    fireEvent.click(screen.getByRole("button", { name: "Nouveau snippet" }));
    fireEvent.change(screen.getByLabelText("Titre du snippet"), { target: { value: "Invalid draft" } });
    const textInput = screen.getByLabelText("Texte à insérer");
    fireEvent.change(textInput, { target: { value: "line one\nline two" } });
    expect((screen.getByRole("button", { name: "Enregistrer le snippet" }) as HTMLButtonElement).disabled).toBe(true);
    expect(calls.some((call) => call.method === "POST" && call.path === "/snippets")).toBe(false);

    fireEvent.change(textInput, { target: { value: "😀".repeat(1025) } });
    expect((screen.getByRole("button", { name: "Enregistrer le snippet" }) as HTMLButtonElement).disabled).toBe(true);
    expect(calls.some((call) => call.method === "POST" && call.path === "/snippets")).toBe(false);
  });

  it("does not delete a snippet when the confirmation is cancelled", async () => {
    const { api, calls } = apiForSnippets();
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    try {
      await readyTerminal(api);
      fireEvent.click(screen.getByRole("button", { name: "Snippets" }));
      await screen.findByText("Lister les pods");
      fireEvent.click(screen.getByRole("button", { name: "Supprimer le snippet" }));
      expect(calls.some((call) => call.method === "DELETE" && call.path.startsWith("/snippets/"))).toBe(false);
    } finally {
      confirm.mockRestore();
    }
  });

  it("creates, edits and deletes snippets through the Gateway", async () => {
    const { api, calls, snippets } = apiForSnippets();
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
    await readyTerminal(api);
    fireEvent.click(screen.getByRole("button", { name: "Snippets" }));
    await waitFor(() => expect(screen.getByText("Lister les pods")).toBeTruthy());

    fireEvent.click(screen.getByRole("button", { name: "Nouveau snippet" }));
    fireEvent.change(screen.getByLabelText("Titre du snippet"), { target: { value: "Redémarrer un déploiement" } });
    fireEvent.change(screen.getByLabelText("Texte à insérer"), { target: { value: "kubectl rollout restart deploy/api" } });
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer le snippet" }));
    await waitFor(() => expect(calls.some((call) => call.method === "POST" && call.path === "/snippets")).toBe(true));
    expect(snippets()).toHaveLength(2);

    const editButtons = screen.getAllByRole("button", { name: "Modifier le snippet" });
    fireEvent.click(editButtons[0]);
    fireEvent.change(screen.getByLabelText("Texte à insérer"), { target: { value: "kubectl rollout status deploy/api" } });
    fireEvent.click(screen.getByRole("button", { name: "Enregistrer le snippet" }));
    await waitFor(() => expect(calls.some((call) => call.method === "PUT" && call.path.endsWith("b".repeat(32)))).toBe(true));

    const deleteButtons = screen.getAllByRole("button", { name: "Supprimer le snippet" });
    fireEvent.click(deleteButtons[0]);
    await waitFor(() => expect(calls.some((call) => call.method === "DELETE" && call.path.endsWith("b".repeat(32)))).toBe(true));
    expect(snippets()).toHaveLength(1);
    confirm.mockRestore();
  });
});
