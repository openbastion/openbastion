import { ReactNode } from "react";
import { act } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api, type Account, type Session } from "../../shared/api";
import { accountMatchesFilterRule } from "../../shared/savedAccountViews";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { SessionDetail } from "../sessions/SessionDetail";
import TerminalPanel from "../sessions/TerminalPanel";
import { accountState } from "./AccountTable";
import { Accounts } from "./Accounts";
import { commandWords } from "./OnboardAccount";

const mocks = vi.hoisted(() => ({ sockets: [] as { url: string; sent: unknown[]; closed: number; fire: (type: string, event?: object) => void }[], pastes: [] as string[], disposed: 0 }));
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80; rows = 24;
    constructor(public options: object) {}
    loadAddon() {} open() {} focus() {} resize() {} dispose() { mocks.disposed += 1; }
    onResize() { return { dispose() {} }; }
    paste(value: string) { mocks.pastes.push(value); }
  },
}));
vi.mock("@xterm/addon-attach", () => ({ AttachAddon: class {} }));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { fit() {} } }));
vi.mock("@xterm/addon-search", () => ({ SearchAddon: class {} }));
vi.mock("@xterm/addon-program-status", () => ({ ProgramStatusAddon: class { onChange() { return { dispose() {} }; } } }));
vi.mock("@xterm/addon-web-fonts", () => ({ WebFontsAddon: class {} }));
vi.mock("@xterm/addon-web-links", () => ({ WebLinksAddon: class {} }));

class FakeSocket {
  static OPEN = 1;
  readyState = 1;
  protocol = "openbastion.terminal.v1";
  sent: unknown[] = [];
  closed = 0;
  private listeners = new Map<string, Set<(event: object) => void>>();
  constructor(public url: string) { mocks.sockets.push(this); }
  addEventListener(type: string, listener: (event: object) => void) { this.listeners.set(type, (this.listeners.get(type) ?? new Set()).add(listener)); }
  removeEventListener(type: string, listener: (event: object) => void) { this.listeners.get(type)?.delete(listener); }
  send(data: unknown) { this.sent.push(data); }
  close() { this.closed += 1; }
  fire(type: string, event: object = {}) { for (const listener of [...(this.listeners.get(type) ?? [])]) listener({ type, ...event }); }
}
beforeEach(() => { mocks.sockets = []; mocks.pastes = []; mocks.disposed = 0; vi.stubGlobal("WebSocket", FakeSocket); });
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const signedIn = (api: Api, node: ReactNode, sub = "alice") => render(<SignedInContext.Provider value={{ api, who: { sub, username: sub, roles: [], exp: 9999999999 }, signOut: () => {} }}>{node}</SignedInContext.Provider>);
const page = (items: unknown[]) => ({ body: { items, page: 1, pageSize: 20, totalItems: items.length } });
const pem = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----";
const kubernetes = { certificateAuthority: pem, serverName: "kubernetes", namespace: "shop", pod: "web-0", container: "app", command: ["/bin/sh", "-l"], nodeAccessAllowed: false };
const account: Account = { id: "acc_pod", name: "web", username: "ob-exec", targetHost: "k8s.example:6443", protocol: "kubernetes", rotationPolicy: "manual", createdAt: "2026-12-26T10:00:00Z", kubernetes };
const field = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const openAccounts = async () => fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 });

describe("ADR-0238 a Kubernetes account", () => {
  it("is onboarded with its cluster, its pod and its token, without a host key, a rotation nor node access", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([]), "POST /vault/accounts": { status: 201 } });
    signedIn(api, <Accounts />);
    await openAccounts();
    fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
    expect(screen.queryByLabelText("Pod (nom exact)")).toBeNull();
    field("Protocole", "kubernetes");
    expect(screen.queryByLabelText("Base de données")).toBeNull();
    expect(screen.getByText(/droits du compte de service de ce pod/)).toBeTruthy();
    field("Identifiant", "acc_pod"); field("Nom", "web"); field("Compte de service du jeton", "ob-exec"); field("Cible (hôte:port)", "k8s.example:6443");
    field("Namespace", "shop"); field("Pod (nom exact)", "web-0"); field("Conteneur", "app"); field("Shell", "/bin/bash\n--rcfile\nmy file\n");
    field("Nom du serveur d'API", "kubernetes"); field("Autorité de certification du cluster (PEM)", pem); field("Jeton du compte de service", "tok");
    expect(screen.getByLabelText("Jeton du compte de service").getAttribute("type")).toBe("password");
    fireEvent.submit(screen.getByLabelText("Conteneur").closest("form")!);
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    const { nodeAccessAllowed: _, ...target } = kubernetes;
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({
      id: "acc_pod", name: "web", username: "ob-exec", targetHost: "k8s.example:6443", protocol: "kubernetes", rotationPolicy: "manual", reconciliationAccountId: "", hostKey: "",
      approvalRequired: false, initialSecret: btoa("tok"), kubernetes: { ...target, command: ["/bin/bash", "--rcfile", "my file"] },
    });
  });

  it("is onboarded by labels, with a warning about what its token then allows", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([]), "POST /vault/accounts": { status: 201 } });
    signedIn(api, <Accounts />);
    await openAccounts();
    fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
    field("Protocole", "kubernetes");
    expect(screen.queryByText(/c'est le namespace, et non l'étiquette/)).toBeNull();
    field("Pod désigné par", "labels");
    expect(screen.queryByLabelText("Pod (nom exact)")).toBeNull();
    expect(screen.getByText(/c'est le namespace, et non l'étiquette/)).toBeTruthy();
    field("Étiquettes du pod", "app=web"); field("Namespace", "shop");
    fireEvent.submit(screen.getByLabelText("Conteneur").closest("form")!);
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    const sent = (calls.find((c) => c.method === "POST")!.body as { kubernetes: object }).kubernetes;
    expect(sent).toMatchObject({ namespace: "shop", podSelector: "app=web" });
    expect(sent).not.toHaveProperty("pod");
  });

  it("shows which pods its sessions choose among", async () => {
    const { pod: _, ...target } = kubernetes;
    signedIn(fakeApi({ "GET /vault/accounts": page([{ ...account, kubernetes: { ...target, podSelector: "app=web,tier=front" } }]) }).api, <Accounts />);
    await openAccounts();
    expect(await screen.findByText("Pods au choix : app=web,tier=front")).toBeTruthy();
    expect(screen.getByText("Jeton valable pour tout le namespace")).toBeTruthy();
    expect(document.body.textContent).not.toContain("undefined");
  });

  it("keeps an argument that holds spaces in one word", () => {
    expect(commandWords("/bin/sh\r\n-c\n  exec bash \n\n")).toEqual(["/bin/sh", "-c", "  exec bash "]);
  });

  it("says where its shell opens, and is known by the cluster given with it", async () => {
    signedIn(fakeApi({ "GET /vault/accounts": page([account]) }).api, <Accounts />);
    await openAccounts();
    expect(await screen.findByText("shop/web-0")).toBeTruthy();
    expect(screen.getByText("/bin/sh -l")).toBeTruthy();
    expect(screen.getByText("Dans le pod : droits de son compte de service")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /certificat/i })).toBeNull();
    expect(screen.queryByText("Accès au nœud permis")).toBeNull();
    expect(accountState(account)).toBe("available");
    expect(accountState({ ...account, kubernetes: undefined })).toBe("unpinned");
    expect(accountMatchesFilterRule(account, { field: "identity", comparison: "is", value: "pinned" } as never)).toBe(true);
  });

  it("reaches the node only after a confirmation that says what it gives away", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([account]), "PUT /vault/accounts/acc_pod/kubernetes-node-access": { body: {} } });
    signedIn(api, <Accounts />);
    await openAccounts();
    fireEvent.click(await screen.findByRole("button", { name: "Permettre l'accès au nœud" }));
    const dialog = within(await screen.findByRole("alertdialog"));
    expect(dialog.getByText(/prend le contrôle du nœud/)).toBeTruthy();
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
    fireEvent.click(dialog.getByRole("button", { name: "Permettre l'accès au nœud" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")).toMatchObject({ path: "/vault/accounts/acc_pod/kubernetes-node-access", body: { nodeAccessAllowed: true } }));
  });

  it("changes the cluster it recognises, and shows why the Vault refused", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([account]), "PUT /vault/accounts/acc_pod/kubernetes-authority": { status: 400, body: { message: "serverName is wrong" } } });
    signedIn(api, <Accounts />);
    await openAccounts();
    fireEvent.click(await screen.findByRole("button", { name: "Autorité du cluster" }));
    const dialog = within(await screen.findByRole("dialog"));
    fireEvent.change(dialog.getByLabelText("Nom du serveur d'API"), { target: { value: "other" } });
    fireEvent.click(dialog.getByRole("button", { name: "Enregistrer l'autorité" }));
    await dialog.findByText(/serverName is wrong/);
    expect(calls.find((c) => c.method === "PUT")!.body).toEqual({ certificateAuthority: pem, serverName: "other" });
  });
});

describe("ADR-0238 a Kubernetes session", () => {
  const session: Session = { id: "sess_1", status: "active", protocol: "kubernetes", requestedBy: "alice", privilegedAccountId: "acc_pod", justification: "j", breakGlass: false, createdAt: "2026-12-26T10:00:00Z", expiresAt: "2030-01-01T00:00:00Z" };

  it("opens its terminal for its holder alone, and no ticket nor client of one's own", () => {
    const open = vi.fn();
    const detail = <SessionDetail session={session} onOpenScreen={vi.fn()} onOpenWorkbench={vi.fn()} onOpenTerminal={open} onConnectSsh={vi.fn()} onTerminate={vi.fn()} />;
    const button = () => screen.getByRole("button", { name: "Ouvrir le terminal" }) as HTMLButtonElement;
    const other = signedIn(fakeApi({}).api, detail, "bob");
    expect(button().disabled).toBe(true);
    other.unmount();
    signedIn(fakeApi({}).api, detail);
    expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual(["Ouvrir le terminal", "Mettre fin"]);
    fireEvent.click(button());
    expect(open).toHaveBeenCalledWith("sess_1");
  });

  const attachId = "a".repeat(32);
  function gateway(connect: object = {}, status = 200) {
    const calls: [string, RequestCredentials | undefined, unknown][] = [];
    const api = new Api(async (input, init) => {
      calls.push([String(input), init?.credentials, JSON.parse(String(init?.body))]);
      if (String(input).endsWith("/connect")) return new Response(JSON.stringify(status === 200 ? { protocol: "kubernetes", channel: "terminal", attach: "/sessions/sess_1/terminal", attachId, expiresAt: "2030-01-01T00:00:00Z", ...connect } : { message: "no" }), { status });
      return new Response(JSON.stringify({ ticket: "t".repeat(43), attachId, protocol: "kubernetes", channel: "terminal", expiresAt: new Date(Date.now() + 20_000).toISOString() }));
    });
    return { api, calls };
  }
  const phase = () => screen.getByRole("region", { name: "Sortie du terminal" }).getAttribute("data-phase");
  async function live(n = 0) {
    await waitFor(() => expect(mocks.sockets.length).toBe(n + 1));
    await act(async () => {
      mocks.sockets[n].fire("open");
      mocks.sockets[n].fire("message", { data: JSON.stringify({ type: "attached", protocol: "kubernetes", channel: "terminal", attachId }) });
    });
    await waitFor(() => expect(phase()).toBe("ready"));
    return mocks.sockets[n];
  }

  it("is given its connection with the browser's cookie, and its ticket never in the address", async () => {
    const { api, calls } = gateway();
    const panel = signedIn(api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
    const socket = await live();
    expect(calls).toEqual([["/sessions/sess_1/connect", "same-origin", { transport: "web_terminal" }], ["/sessions/sess_1/attach-ticket", "same-origin", { attachId }]]);
    expect(socket.url).toMatch(/\/sessions\/sess_1\/terminal$/);
    expect(socket.sent[0]).toBe(JSON.stringify({ type: "attach", ticket: "t".repeat(43) }));
    panel.unmount();
    expect(socket.closed).toBe(1);
    expect(mocks.disposed).toBe(1);
  });

  const offer = (change: object = {}) => JSON.stringify({ type: "choose-pod", protocol: "kubernetes", channel: "terminal", pods: ["web-0", "web-1"], cut: true, ...change });

  it("asks in which pod to open, and sends that choice once", async () => {
    signedIn(gateway().api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    const socket = mocks.sockets[0];
    await act(async () => { socket.fire("open"); socket.fire("message", { data: offer() }); });
    const group = within(screen.getByRole("group", { name: "Dans quel pod ouvrir le shell ?" }));
    expect(group.getAllByRole("button").map((b) => b.textContent)).toEqual(["web-0", "web-1"]);
    expect(group.getByText(/Seuls 2 pods sont montrés/)).toBeTruthy();
    expect(phase()).toBe("choosing");
    expect(socket.sent).toHaveLength(1);
    fireEvent.click(group.getByRole("button", { name: "web-1" }));
    expect(socket.sent.slice(1)).toEqual([JSON.stringify({ type: "choose-pod", pod: "web-1" })]);
    expect(screen.queryByRole("group", { name: "Dans quel pod ouvrir le shell ?" })).toBeNull();
    await act(async () => socket.fire("message", { data: JSON.stringify({ type: "attached", protocol: "kubernetes", channel: "terminal", attachId }) }));
    await waitFor(() => expect(phase()).toBe("ready"));
  });

  it("waits for the person without a limit of its own, then for the shell with one", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      signedIn(gateway().api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
      await waitFor(() => expect(mocks.sockets).toHaveLength(1));
      await act(async () => { mocks.sockets[0].fire("open"); mocks.sockets[0].fire("message", { data: offer() }); });
      await act(async () => { vi.advanceTimersByTime(55_000); });
      expect(phase()).toBe("choosing");
      fireEvent.click(screen.getByRole("button", { name: "web-0" }));
      await act(async () => { vi.advanceTimersByTime(26_000); });
      expect(phase()).toBe("failed");
      expect(screen.getByText(/ne s'est pas ouvert à temps/)).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows no list it does not recognise, no second one, and says when the choice came too late", async () => {
    for (const messages of [[offer({ pods: [] })], [offer({ pods: ["<b>x</b>"] })], [offer({ pods: ["a", "a"] })], [offer({ protocol: "ssh" })], [offer({ node: "n1" })], [offer({ pods: Array.from({ length: 101 }, (_, i) => `p-${i}`) })],
      [offer(), offer()], [offer(), JSON.stringify({ type: "attached", protocol: "kubernetes", channel: "terminal", attachId })]]) {
      mocks.sockets = [];
      signedIn(gateway().api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
      await waitFor(() => expect(mocks.sockets).toHaveLength(1));
      await act(async () => { mocks.sockets[0].fire("open"); for (const data of messages) mocks.sockets[0].fire("message", { data }); });
      expect(phase()).toBe("failed");
      expect(screen.queryByRole("group", { name: "Dans quel pod ouvrir le shell ?" })).toBeNull();
      cleanup();
    }
    mocks.sockets = [];
    signedIn(gateway().api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    await act(async () => { mocks.sockets[0].fire("open"); mocks.sockets[0].fire("message", { data: offer() }); });
    await act(async () => mocks.sockets[0].fire("close", { code: 1008, reason: "pod_not_chosen" }));
    expect(screen.getByText(/n'a été choisi à temps/)).toBeTruthy();
  });

  it("says why it ended in this page's words, and connects again only on a click", async () => {
    const { api, calls } = gateway();
    signedIn(api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
    const socket = await live();
    await act(async () => socket.fire("close", { code: 1008, reason: "recording_unavailable" }));
    expect(screen.getByText(/L'enregistrement ne répond plus/)).toBeTruthy();
    expect(calls).toHaveLength(2);
    fireEvent.click(screen.getByRole("button", { name: "Ouvrir une nouvelle connexion" }));
    const again = await live(1);
    await act(async () => again.fire("close", { code: 1008, reason: "<b>pod web-0 forbidden</b>" }));
    expect(screen.getByText(/Aucune reconnexion automatique/)).toBeTruthy();
    expect(document.body.textContent).not.toContain("forbidden");
  });

  it("explains a refusal before the shell opened, and takes no answer of another session", async () => {
    signedIn(gateway().api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
    await waitFor(() => expect(mocks.sockets).toHaveLength(1));
    await act(async () => { mocks.sockets[0].fire("open"); mocks.sockets[0].fire("close", { code: 1008, reason: "token_too_broad" }); });
    await screen.findByText(/a plus de droits que ce qu'il faut/);
    cleanup();
    signedIn(gateway({ attach: "/sessions/sess_2/terminal" }).api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
    await screen.findByText(/réponse inattendue/);
    cleanup();
    signedIn(gateway({}, 409).api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
    await screen.findByText(/^409/);
    expect(mocks.sockets).toHaveLength(1);
  });

  it("sends a paste that could run by itself only once it was confirmed", async () => {
    signedIn(gateway().api, <TerminalPanel sessionId="sess_1" onClose={vi.fn()} />);
    await live();
    const paste = () => act(() => {
      const event = Object.assign(new Event("paste", { bubbles: true, cancelable: true }), { clipboardData: { getData: () => "ls\nid\n" } });
      screen.getByRole("region", { name: "Sortie du terminal" }).firstElementChild!.dispatchEvent(event);
    });
    paste();
    fireEvent.click(within(screen.getByRole("alertdialog", { name: "Coller 2 lignes ?" })).getByRole("button", { name: "Annuler" }));
    expect(mocks.pastes).toEqual([]);
    paste();
    fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Coller" }));
    expect(mocks.pastes).toEqual(["ls\nid\n"]);
  });
});
