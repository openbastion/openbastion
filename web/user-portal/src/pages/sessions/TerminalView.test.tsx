import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { Api } from "../../shared/api";

const mocks = vi.hoisted(() => ({ attaches: [] as unknown[], sockets: [] as FakeSocket[], webFontOptions: [] as boolean[], pastes: [] as string[], terminals: [] as FakeTerminal[] }));

interface FakeTerminal { options: { screenReaderMode?: boolean }; element?: HTMLElement; focused: number; disposed: boolean; pastes: string[]; resized?: (size: { cols: number; rows: number }) => void }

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
    cols = 80; rows = 24; focused = 0; disposed = false; pastes: string[] = []; element?: HTMLElement;
    constructor(public options: { screenReaderMode?: boolean }) { mocks.terminals.push(this); }
    loadAddon(addon: { activate?: (terminal: unknown) => void }) { addon.activate?.(this); }
    open(element: HTMLElement) { this.element = element; } focus() { this.focused += 1; } dispose() { this.disposed = true; } resize(cols: number, rows: number) { this.cols = cols; this.rows = rows; }
    resized?: (size: { cols: number; rows: number }) => void;
    onResize(listener: (size: { cols: number; rows: number }) => void) { this.resized = listener; return { dispose() {} }; }
    paste(value: string) { mocks.pastes.push(value); this.pastes.push(value); }
  },
}));
vi.mock("@xterm/addon-attach", () => ({ AttachAddon: class { constructor(public socket: WebSocket) { mocks.attaches.push(this); } activate() {} dispose() {} } }));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { activate() {} fit() {} dispose() {} } }));
vi.mock("@xterm/addon-search", () => ({ SearchAddon: class { activate() {} dispose() {} findNext() { return false; } findPrevious() { return false; } } }));
vi.mock("@xterm/addon-program-status", () => ({ ProgramStatusAddon: class { activate() {} dispose() {} onChange() { return { dispose() {} }; } } }));
vi.mock("@xterm/addon-web-fonts", () => ({ WebFontsAddon: class { constructor(initialRelayout: boolean) { mocks.webFontOptions.push(initialRelayout); } activate() {} dispose() {} } }));
vi.mock("@xterm/addon-web-links", () => ({ WebLinksAddon: class { activate() {} dispose() {} } }));

import { TerminalView } from "./TerminalView";
import { OpenTerminals, TerminalWorkspaceProvider } from "../../app/TerminalWorkspace";

const names = new Map([["acc_web", "Serveur web"], ["acc_db", "Base de données"]]);

// The page as the router shows it: the address says the tab, "away" is any other page.
function Portal({ api, start = "s1" }: { api: Api; start?: string }) {
  const [at, setAt] = useState<string | null>(start);
  return (
    <TerminalWorkspaceProvider api={api} requester="user-1">
      {at === null ? <><h1>Ailleurs</h1><OpenTerminals onReturn={setAt} /></> : <><TerminalView api={api} sessionId={at} requester="user-1" accountNames={names} protocols={["ssh", "kubernetes"]} onShow={setAt} onClose={() => setAt(null)} /><button onClick={() => setAt(null)}>partir</button></>}
    </TerminalWorkspaceProvider>
  );
}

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
    if (path.endsWith("/connect")) return new Response(JSON.stringify({ protocol: "ssh", channel: "terminal", attach: "/sessions/s1/terminal", attachId: "a".repeat(32), expiresAt: new Date(Date.now() + 60_000).toISOString() }));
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
    if (path.endsWith("/connect")) return new Response(JSON.stringify({ protocol: "ssh", channel: "terminal", attach: "/sessions/s1/terminal", attachId: "a".repeat(32), expiresAt: new Date(Date.now() + 60_000).toISOString() }));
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
  mocks.terminals = [];
  vi.stubGlobal("WebSocket", FakeSocket);
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

describe("TerminalView WebSocket attach ordering", () => {
  it("does not load AttachAddon until the Gateway acknowledges the one-time ticket", async () => {
    const { api, calls } = apiFor();
    render(<Portal api={api} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    expect(calls.filter((path) => path !== "/sessions/s1")).toEqual(["/sessions/s1/connect", "/sessions/s1/attach-ticket"]);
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
    render(<Portal api={api} />);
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
    render(<Portal api={api} />);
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
    const terminal = screen.getByRole("region", { name: "Sortie du terminal" });
    const body = terminal.closest('[data-slot="terminal-body"]') as HTMLElement;
    expect(body).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Snippets" }));
    const panel = await screen.findByRole("complementary", { name: "Bibliothèque de snippets" });
    // Two children: the terminal column, then the panel. CSS puts them side by side when wide.
    const main = terminal.closest('[data-slot="terminal-main"]');
    expect(main).toBeTruthy();
    expect([...body.children]).toEqual([main, panel]);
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

const inAnHour = () => new Date(Date.now() + 3_600_000).toISOString();
const row = (id: string, account: string, over: Record<string, unknown> = {}) => ({
  id, status: "active", protocol: "ssh", requestedBy: "user-1", privilegedAccountId: account,
  justification: "maintenance", breakGlass: false, approvalRequired: false, expiresAt: inAnHour(), ...over,
});

// A Gateway with several sessions: each connect is another attach, each ticket is for one of them.
function gateway(rows = [row("s1", "acc_web"), row("s2", "acc_db"), row("s3", "acc_win", { protocol: "rdp" })], over: (method: string, path: string) => Response | undefined = () => undefined) {
  const calls: string[] = [];
  let attaches = 0;
  const api = new Api(async (path, init) => {
    const method = init?.method ?? "GET";
    calls.push(`${method} ${path}`);
    const answer = over(method, path);
    if (answer) return answer;
    const id = path.split("/")[2];
    if (path.startsWith("/me/sessions")) return new Response(JSON.stringify({ sessions: rows, next: "" }));
    if (path.endsWith("/connect")) return new Response(JSON.stringify({ protocol: "ssh", channel: "terminal", attach: `/sessions/${id}/terminal`, attachId: String(attaches++).padStart(32, "a"), expiresAt: inAnHour() }));
    if (path.endsWith("/attach-ticket")) return new Response(JSON.stringify({ ticket: "T".repeat(43), attachId: JSON.parse(String(init?.body)).attachId, protocol: "ssh", channel: "terminal", expiresAt: new Date(Date.now() + 20_000).toISOString() }));
    if (method === "DELETE") return new Response(null, { status: 204 });
    const found = rows.find((item) => item.id === id);
    return found ? new Response(JSON.stringify(found)) : new Response("not found", { status: 404 });
  });
  return { api, calls, rows };
}

// The nth connection is accepted by the Gateway: its pane is live.
async function live(n: number): Promise<FakeSocket> {
  await waitFor(() => expect(mocks.sockets.length).toBeGreaterThan(n));
  const socket = mocks.sockets[n];
  await act(async () => {
    socket.open();
    socket.message(JSON.stringify({ type: "attached", protocol: "ssh", channel: "terminal", attachId: String(n).padStart(32, "a") }));
  });
  await waitFor(() => expect(mocks.attaches).toHaveLength(mocks.sockets.filter((s) => s.sent.length > 1).length));
  return socket;
}
const pane = (n: number) => screen.getByRole("group", { name: `Volet ${n}` });
const paneNames = () => screen.getAllByRole("group", { name: /^Volet / }).map((item) => item.getAttribute("aria-label"));
const button = (name: string | RegExp) => screen.getByRole("button", { name });
function paste(n: number, value: string) {
  const event = new Event("paste", { bubbles: true, cancelable: true });
  Object.assign(event, { clipboardData: { getData: () => value } });
  act(() => { mocks.terminals[n].element!.dispatchEvent(event); });
  return event;
}

describe("the panes of one session (ADR-0201)", () => {
  it("opens up to four panes, one connection each, and says which one has the keyboard", async () => {
    const { api, calls } = gateway();
    render(<Portal api={api} />);
    await live(0);
    for (let n = 1; n < 4; n++) {
      fireEvent.click(button("Ajouter un volet"));
      await live(n);
    }
    expect(paneNames()).toEqual(["Volet 1", "Volet 2", "Volet 3", "Volet 4"]);
    expect(calls.filter((c) => c === "POST /sessions/s1/connect")).toHaveLength(4);
    expect(calls.filter((c) => c === "POST /sessions/s1/attach-ticket")).toHaveLength(4);
    expect(button("Ajouter un volet")).toHaveProperty("disabled", true);
    expect(within(pane(4)).getByText("Clavier ici")).toBeTruthy();
    expect(within(pane(1)).queryByText("Clavier ici")).toBeNull();

    const before = mocks.terminals[1].focused;
    fireEvent.focus(within(pane(2)).getByRole("region"));
    expect(within(pane(2)).getByText("Clavier ici")).toBeTruthy();
    expect(within(pane(4)).queryByText("Clavier ici")).toBeNull();
    expect(mocks.terminals[1].focused).toBe(before + 1);
  });

  it("inserts a snippet in the pane that has the keyboard, and in no other", async () => {
    const { api } = gateway(undefined, (_method, path) => path === "/snippets" ? new Response(JSON.stringify({ snippets: [{ id: "snp_" + "a".repeat(32), title: "Date", text: "date", createdAt: inAnHour(), updatedAt: inAnHour() }] })) : undefined);
    render(<Portal api={api} />);
    await live(0);
    fireEvent.click(button("Ajouter un volet"));
    await live(1);
    fireEvent.focus(within(pane(1)).getByRole("region"));
    fireEvent.click(button("Snippets"));
    fireEvent.click(await screen.findByRole("button", { name: "Insérer dans le terminal" }));
    expect(mocks.terminals.map((t) => t.pastes)).toEqual([["date"], []]);
  });

  it("closes one pane alone, and gives the keyboard to its neighbour", async () => {
    const { api, calls } = gateway();
    render(<Portal api={api} />);
    const first = await live(0);
    fireEvent.click(button("Ajouter un volet"));
    const second = await live(1);
    fireEvent.click(button("Fermer le volet 2"));
    expect(second.readyState).toBe(FakeSocket.CLOSED);
    expect(first.readyState).toBe(FakeSocket.OPEN);
    expect(mocks.terminals.map((t) => t.disposed)).toEqual([false, true]);
    expect(pane(1).getAttribute("data-focused")).toBe("true");
    expect(calls.some((c) => c.startsWith("DELETE"))).toBe(false);
  });

  it("never connects again by itself: a cut pane says so, and a click opens another connection", async () => {
    const { api, calls } = gateway();
    render(<Portal api={api} />);
    const socket = await live(0);
    await act(async () => socket.close());
    expect(await screen.findByText(/Aucune reconnexion automatique/)).toBeTruthy();
    expect(calls.filter((c) => c.endsWith("/connect"))).toHaveLength(1);
    fireEvent.click(button("Rouvrir le volet 1 avec une nouvelle connexion"));
    await live(1);
    expect(calls.filter((c) => c.endsWith("/connect"))).toHaveLength(2);
    expect(mocks.terminals[0].disposed).toBe(true);
    expect(screen.queryByText(/Aucune reconnexion automatique/)).toBeNull();
  });

  // The Gateway and the proxy cut a terminal whose resizes reach them less than a second apart.
  it("spaces the resizes by more than the Gateway's second, and sends the last size", async () => {
    render(<Portal api={gateway().api} />);
    const socket = await live(0);
    const sizes = () => socket.sent.filter((data): data is string => typeof data === "string" && data.includes("resize")).map((data) => JSON.parse(data) as { cols: number });
    expect(sizes()).toHaveLength(1);
    const ready = Date.now();
    mocks.terminals[0].resized!({ cols: 90, rows: 24 });
    mocks.terminals[0].resized!({ cols: 100, rows: 24 });
    expect(sizes()).toHaveLength(1);
    await waitFor(() => expect(sizes()).toHaveLength(2), { timeout: 4000, interval: 10 });
    expect(Date.now() - ready).toBeGreaterThan(1200);
    expect(sizes()[1].cols).toBe(100);
  });

  it.each([
    ["expired", "La session a expiré : le terminal est fermé."],
    ["terminated", "La session est terminée : le terminal est fermé."],
  ])("says the session is %s when the server does, and offers no other connection", async (status, words) => {
    const { api, rows } = gateway();
    render(<Portal api={api} />);
    const socket = await live(0);
    rows[0].status = status;
    await act(async () => socket.close());
    expect(await screen.findByText(words)).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Rouvrir/ })).toBeNull();
  });

  it("says why a connection is refused in the portal's words, never the server's", async () => {
    const { api } = gateway(undefined, (_method, path) => path.endsWith("/connect") ? new Response(JSON.stringify({ message: "proxy-7 internal" }), { status: 429, headers: { "Retry-After": "7" } }) : undefined);
    render(<Portal api={api} />);
    expect(await screen.findByText(/dans 7 s/)).toBeTruthy();
    expect(screen.queryByText(/proxy-7/)).toBeNull();
    expect(mocks.sockets).toHaveLength(0);
  });

  it("turns the screen reader mode on for the open panes and for the next ones", async () => {
    const { api } = gateway();
    render(<Portal api={api} />);
    await live(0);
    expect(mocks.terminals[0].options.screenReaderMode).toBe(false);
    fireEvent.click(button("Mode lecteur d'écran"));
    expect(button("Mode lecteur d'écran").getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(button("Ajouter un volet"));
    await live(1);
    expect(mocks.terminals.map((t) => t.options.screenReaderMode)).toEqual([true, true]);
  });
});

describe("a shell in a pod (ADR-0238)", () => {
  const pod = () => gateway([row("s1", "acc_web", { protocol: "kubernetes" })], (_method, path) => {
    if (path.endsWith("/connect")) return new Response(JSON.stringify({ protocol: "kubernetes", channel: "terminal", attach: "/sessions/s1/terminal", attachId: "a".repeat(32), expiresAt: inAnHour() }));
    if (path.endsWith("/attach-ticket")) return new Response(JSON.stringify({ ticket: "T".repeat(43), attachId: "a".repeat(32), protocol: "kubernetes", channel: "terminal", expiresAt: new Date(Date.now() + 20_000).toISOString() }));
    return undefined;
  });
  const ack = (protocol: string) => JSON.stringify({ type: "attached", protocol, channel: "terminal", attachId: "a".repeat(32) });

  it("opens in the same pane, and says why the proxy ended it", async () => {
    render(<Portal api={pod().api} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    await act(async () => { mocks.sockets[0].open(); mocks.sockets[0].message(ack("kubernetes")); });
    await waitFor(() => expect(mocks.attaches).toHaveLength(1));
    await act(async () => mocks.sockets[0].dispatch("close", { code: 1008, reason: "proxy_stopping" }));
    expect(await screen.findByText(/Le bastion redémarre/)).toBeTruthy();
    expect(button(/Rouvrir/)).toBeTruthy();
  });

  it("asks in which pod to open, then opens there", async () => {
    render(<Portal api={pod().api} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    await act(async () => { mocks.sockets[0].open(); mocks.sockets[0].message(JSON.stringify({ type: "choose-pod", protocol: "kubernetes", channel: "terminal", pods: ["web-0", "web-1"], cut: true })); });
    const group = await screen.findByRole("group", { name: "Dans quel pod ouvrir le shell ?" });
    expect(group.textContent).toContain("Seuls 2 pods sont montrés");
    expect(mocks.attaches).toHaveLength(0);
    fireEvent.click(button(/^web-1$/));
    expect(mocks.sockets[0].sent.at(-1)).toBe(JSON.stringify({ type: "choose-pod", pod: "web-1" }));
    expect(screen.queryByRole("group", { name: "Dans quel pod ouvrir le shell ?" })).toBeNull();
    await act(async () => mocks.sockets[0].message(ack("kubernetes")));
    await waitFor(() => expect(mocks.attaches).toHaveLength(1));
  });

  it("says why it did not open, and refuses the acknowledgement of another protocol", async () => {
    render(<Portal api={pod().api} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    await act(async () => { mocks.sockets[0].open(); mocks.sockets[0].dispatch("close", { code: 1008, reason: "node_access" }); });
    expect(await screen.findByText(/peut agir sur le nœud/)).toBeTruthy();
    fireEvent.click(button(/Rouvrir/));
    await waitFor(() => expect(mocks.sockets).toHaveLength(2));
    await act(async () => { mocks.sockets[1].open(); mocks.sockets[1].message(ack("ssh")); });
    expect(await screen.findByText(/refusé le rattachement/)).toBeTruthy();
    expect(mocks.attaches).toHaveLength(0);
  });

  it("is offered beside the SSH sessions, which are not when their terminal is off", async () => {
    const rows = [row("s1", "acc_web"), row("s2", "acc_db", { protocol: "kubernetes" }), row("s3", "acc_ssh")];
    for (const [protocols, names] of [[["ssh", "kubernetes"], ["Base de données", "acc_ssh"]], [["kubernetes"], ["Base de données"]]] as const) {
      const { api } = gateway(rows);
      const page = render(<TerminalWorkspaceProvider api={api} requester="user-1"><TerminalView api={api} sessionId="s1" requester="user-1" accountNames={new Map([["acc_db", "Base de données"]])} protocols={protocols} onShow={() => undefined} onClose={() => undefined} /></TerminalWorkspaceProvider>);
      fireEvent.click(button("+ Nouvel onglet"));
      const offered = await within(screen.getByRole("group", { name: "Ouvrir une session active dans un onglet" })).findAllByRole("button");
      expect(offered.map((item) => item.textContent)).toEqual(names);
      page.unmount();
    }
  });
});

describe("the tabs of the terminals (ADR-0201)", () => {
  it("offers the person's other active SSH sessions, and opens one in its own tab", async () => {
    const { api, calls } = gateway();
    render(<Portal api={api} />);
    await live(0);
    await screen.findByRole("tab", { name: "Serveur web" });
    fireEvent.click(button("+ Nouvel onglet"));
    const picker = screen.getByRole("group", { name: "Ouvrir une session active dans un onglet" });
    const offered = await within(picker).findAllByRole("button");
    // Not the one already open, not the RDP one; and no field to type an address in.
    expect(offered.map((item) => item.textContent)).toEqual(["Base de données"]);
    expect(within(picker).queryByRole("textbox")).toBeNull();
    expect(calls).toContain("GET /me/sessions?limit=50&status=active");
    fireEvent.click(offered[0]);
    const other = await live(1);
    expect(other.url).toContain("/sessions/s2/terminal");
    expect(mocks.sockets[0].readyState).toBe(FakeSocket.OPEN);
    await waitFor(() => expect(screen.getAllByRole("tab").map((item) => [item.textContent, item.getAttribute("aria-selected")])).toEqual([["Serveur web", "false"], ["Base de données", "true"]]));
  });

  it("keeps a terminal connected while its tab or its page is not shown, and shows the same one again", async () => {
    const { api, calls } = gateway();
    render(<Portal api={api} />);
    const socket = await live(0);
    const element = mocks.terminals[0].element!;
    expect(element.isConnected).toBe(true);
    fireEvent.click(button("partir"));
    expect(screen.getByRole("heading", { name: "Ailleurs" })).toBeTruthy();
    expect(screen.getByText("Un terminal reste ouvert et enregistré.")).toBeTruthy();
    expect(element.isConnected).toBe(false);
    expect(socket.readyState).toBe(FakeSocket.OPEN);
    fireEvent.click(button("Revenir au terminal"));
    expect(within(pane(1)).getByRole("region").contains(element)).toBe(true);
    expect(calls.filter((c) => c.endsWith("/connect"))).toHaveLength(1);
  });

  it("closes the connections of the tab closed, and leaves its session alone", async () => {
    const { api, calls } = gateway();
    render(<Portal api={api} />);
    const socket = await live(0);
    fireEvent.click(button("Fermer le terminal"));
    expect(socket.readyState).toBe(FakeSocket.CLOSED);
    expect(calls.some((c) => c.startsWith("DELETE"))).toBe(false);
    expect(screen.getByRole("heading", { name: "Ailleurs" })).toBeTruthy();
    expect(screen.queryByText(/reste ouvert/)).toBeNull();
  });

  it("closes every terminal when the person signs out", async () => {
    const { api } = gateway();
    const view = render(<Portal api={api} />);
    const first = await live(0);
    fireEvent.click(button("Ajouter un volet"));
    const second = await live(1);
    view.unmount();
    expect([first.readyState, second.readyState]).toEqual([FakeSocket.CLOSED, FakeSocket.CLOSED]);
    expect(mocks.terminals.every((t) => t.disposed)).toBe(true);
  });

  it("opens eight tabs at most, and says so instead of connecting", async () => {
    const rows = Array.from({ length: 9 }, (_, n) => row(`s${n + 1}`, "acc_web"));
    const { api, calls } = gateway(rows);
    let show!: (id: string) => void;
    function Deep() {
      const [at, setAt] = useState("s1");
      show = setAt;
      return <TerminalWorkspaceProvider api={api} requester="user-1"><TerminalView api={api} sessionId={at} requester="user-1" protocols={["ssh"]} accountNames={names} onShow={setAt} onClose={() => undefined} /></TerminalWorkspaceProvider>;
    }
    render(<Deep />);
    for (let n = 2; n <= 9; n++) act(() => show(`s${n}`));
    expect(await screen.findByText(/8 terminaux sont déjà ouverts/)).toBeTruthy();
    expect(screen.getAllByRole("tab")).toHaveLength(8);
    expect(calls).not.toContain("POST /sessions/s9/connect");
    expect(button("+ Nouvel onglet")).toHaveProperty("disabled", true);
  });
});

describe("the names of the tabs (ADR-0201)", () => {
  it("names a tab after its account, and adds the session when two tabs are on the same one", async () => {
    const { api } = gateway([row("s1", "acc_web"), row("s2", "acc_web"), row("s3", "acc_unknown")]);
    render(<Portal api={api} />);
    await live(0);
    await screen.findByRole("tab", { name: "Serveur web" });
    fireEvent.click(button("+ Nouvel onglet"));
    fireEvent.click(await screen.findByRole("button", { description: "s2" }));
    await live(1);
    await screen.findByRole("tab", { name: "Serveur web · s1" });
    expect(screen.getByRole("tab", { name: "Serveur web · s2" })).toBeTruthy();
    fireEvent.click(button("+ Nouvel onglet"));
    fireEvent.click(await screen.findByRole("button", { description: "s3" }));
    await live(2);
    expect(await screen.findByRole("tab", { name: "acc_unknown" })).toBeTruthy();
  });
});

describe("Terminer (ADR-0201)", () => {
  it("asks first, then ends the session and cuts all its panes", async () => {
    const { api, calls } = gateway();
    render(<Portal api={api} />);
    const first = await live(0);
    fireEvent.click(button("Ajouter un volet"));
    const second = await live(1);
    await screen.findByRole("tab", { name: "Serveur web (2 volets)" });
    fireEvent.click(button("Terminer la session"));
    let dialog = screen.getByRole("alertdialog", { name: "Terminer la session sur Serveur web ?" });
    expect(within(dialog).getByText(/ses 2 volets sont coupés/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Annuler" }));
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(calls.some((c) => c.startsWith("DELETE"))).toBe(false);

    fireEvent.click(button("Terminer la session"));
    dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Terminer" }));
    await screen.findByRole("heading", { name: "Ailleurs" });
    expect(calls.filter((c) => c.startsWith("DELETE"))).toEqual(["DELETE /sessions/s1"]);
    expect([first.readyState, second.readyState]).toEqual([FakeSocket.CLOSED, FakeSocket.CLOSED]);
  });

  it("cuts nothing when the server refuses", async () => {
    const { api } = gateway(undefined, (method) => method === "DELETE" ? new Response(JSON.stringify({ message: "internal" }), { status: 403 }) : undefined);
    render(<Portal api={api} />);
    const socket = await live(0);
    fireEvent.click(button("Terminer la session"));
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Terminer" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect(within(dialog).queryByText(/internal/)).toBeNull();
    expect(socket.readyState).toBe(FakeSocket.OPEN);
  });
});

describe("a paste that could run by itself (ADR-0201)", () => {
  it("sends nothing before the person has seen the text and confirmed it", async () => {
    const { api } = gateway();
    render(<Portal api={api} />);
    await live(0);
    for (const value of ["ls\nrm -rf x\n", "one\rtwo", "id\u000f", "\u001b[201~id"]) {
      const event = paste(0, value);
      expect(event.defaultPrevented).toBe(true);
      expect(mocks.pastes).toEqual([]);
      fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Annuler" }));
      expect(screen.queryByRole("alertdialog")).toBeNull();
      expect(mocks.pastes).toEqual([]);
    }
    paste(0, "ls\nrm -rf x\n");
    const dialog = screen.getByRole("alertdialog", { name: "Coller 2 lignes ?" });
    expect(within(dialog).getByLabelText("Texte à coller").textContent).toBe("ls\nrm -rf x\n");
    fireEvent.click(within(dialog).getByRole("button", { name: "Coller" }));
    expect(mocks.pastes).toEqual(["ls\nrm -rf x\n"]);
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("pastes one plain line at once, tabs included, and only in its own pane", async () => {
    const { api } = gateway();
    render(<Portal api={api} />);
    await live(0);
    fireEvent.click(button("Ajouter un volet"));
    await live(1);
    paste(0, "a\tb é");
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(mocks.terminals.map((t) => t.pastes)).toEqual([["a\tb é"], []]);
  });

  it("keeps the event from xterm, whose own handler would send the text at once", async () => {
    render(<Portal api={gateway().api} />);
    await live(0);
    const textarea = document.createElement("textarea");
    const xterm = vi.fn();
    textarea.addEventListener("paste", xterm);
    mocks.terminals[0].element!.append(textarea);
    const event = Object.assign(new Event("paste", { bubbles: true, cancelable: true }), { clipboardData: { getData: () => "a\nb" } });
    act(() => { textarea.dispatchEvent(event); });
    expect(await screen.findByRole("alertdialog")).toBeTruthy();
    expect(xterm).not.toHaveBeenCalled();
    expect(event.defaultPrevented).toBe(true);
  });

  it("sends nothing to a pane cut while the text was being read", async () => {
    const { api } = gateway();
    render(<Portal api={api} />);
    const socket = await live(0);
    paste(0, "a\nb");
    await act(async () => socket.close());
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(mocks.pastes).toEqual([]);
  });
});
