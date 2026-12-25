import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { StrictMode } from "react";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { App } from "../../app/App";
import { validScreenAttach, validScreenAttachTicket } from "./sessions";
import { ScreenView } from "@openbastion/screen";
import {
  remoteScreenFullscreenClass, remoteScreenHudClass, remoteScreenHudIdentityClass, remoteScreenHudMainClass, remoteScreenHudMetricsClass,
  remoteScreenHudPanelClass, remoteScreenHudRecordedClass, remoteScreenHudRemainingClass, remoteScreenToolbarFallbackClass,
  remoteScreenClass, remoteScreenActualClass, remoteScreenCanvasClass, remoteScreenCanvasActualClass, cn,
} from "@openbastion/ui";
import { text as portalText } from "../../shared/text";

// UP-05 (ADR-0162): the screen of an RDP or VNC session, opened from "Mes sessions". One click is
// one POST /sessions/{id}/connect, which lets the browser keep the HttpOnly attach cookie the
// Gateway sets, then one ticket asked for when the socket opens and said as its first message
// (ADR-0201); the answer must be this session's own attach, or nothing
// opens; the screen is the shared @openbastion/screen, in the portal's words; an ended screen is
// reopened by a click, never on its own; the secret paste is not offered here.

type Answer = { status?: number; body?: unknown };
type Call = { method: string; path: string; credentials?: RequestCredentials; body?: unknown };

function fakeApi(routes: Record<string, Answer | Answer[]>) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    calls.push({ method, path: input, credentials: init?.credentials, body: init?.body });
    const entry = routes[`${method} ${input}`] ?? routes[`${method} ${input.split("?")[0]}`];
    const r = Array.isArray(entry) ? entry.shift() : entry;
    if (!r) return new Response("not found", { status: 404 });
    return new Response(r.body === undefined ? "" : JSON.stringify(r.body), { status: r.status ?? 200 });
  });
  return { api, calls };
}

// The sockets the page opens, in order: a WebSocket that connects nowhere.
class FakeSocket {
  static opened: FakeSocket[] = [];
  sent: unknown[] = [];
  readyState: 0 | 1 | 2 | 3 = 1;
  closed = false;
  binaryType: BinaryType = "blob";
  onopen: ((e: Event) => void) | null = null;
  onmessage: ((e: MessageEvent) => void) | null = null;
  onclose: ((e: CloseEvent) => void) | null = null;
  onerror: ((e: Event) => void) | null = null;
  constructor(public url: string, public protocol: string) {
    FakeSocket.opened.push(this);
  }
  send(data: unknown) {
    this.sent.push(data);
  }
  close() {
    this.closed = true;
    this.readyState = 3;
  }
  opened() {
    act(() => this.onopen?.(new Event("open")));
  }
  receive(data: ArrayBuffer) {
    act(() => this.onmessage?.({ data } as MessageEvent));
  }
}

beforeEach(() => {
  FakeSocket.opened = [];
  vi.stubGlobal("WebSocket", FakeSocket);
});
afterEach(() => vi.unstubAllGlobals());

function header(type: number, sequence: bigint, payload: ArrayLike<number>): ArrayBuffer {
  const out = new Uint8Array(32 + payload.length);
  const view = new DataView(out.buffer);
  out[0] = 1;
  out[1] = type;
  view.setBigUint64(4, sequence);
  view.setBigInt64(12, 1_000_000_000n);
  view.setUint32(20, 0);
  view.setUint32(24, 0);
  view.setUint32(28, payload.length);
  out.set(payload, 32);
  return out.buffer;
}
// A HELLO for session id; with a key, it offers the paste of a secret (ADR-0133).
function hello(id: string, protocol: "rdp" | "vnc", withKey = false, resizable = false): ArrayBuffer {
  const bytes = [...new TextEncoder().encode(id)];
  const p = new Uint8Array(14 + bytes.length + (withKey ? 65 : 0));
  const v = new DataView(p.buffer);
  p[0] = protocol === "rdp" ? 1 : 2;
  p[1] = (withKey ? 0x10 : 0) | (resizable ? 0x02 : 0);
  v.setBigUint64(2, 1893456000n);
  v.setUint32(10, bytes.length);
  p.set(bytes, 14);
  if (withKey) {
    const key = new Uint8Array(65).fill(7);
    key[0] = 0x04;
    p.set(key, 14 + bytes.length);
  }
  return header(2, 0n, p);
}
function screenFrame(sequence: bigint, width: number, height: number): ArrayBuffer {
  const png = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 1, 2];
  const out = new Uint8Array(32 + png.length);
  const view = new DataView(out.buffer);
  out[0] = 1;
  out[1] = 1;
  view.setBigUint64(4, sequence);
  view.setBigInt64(12, 1_000_000_000n);
  view.setUint32(20, width);
  view.setUint32(24, height);
  view.setUint32(28, png.length);
  out.set(png, 32);
  return out.buffer;
}

function screenDelta(sequence: bigint, width: number, height: number): ArrayBuffer {
  const png = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 1, 2];
  const payload = new Uint8Array(2 + 20 + png.length);
  const fields = new DataView(payload.buffer);
  fields.setUint16(0, 1);
  fields.setUint32(2, 0);
  fields.setUint32(6, 0);
  fields.setUint32(10, 1);
  fields.setUint32(14, 1);
  fields.setUint32(18, png.length);
  payload.set(png, 22);
  const out = new Uint8Array(32 + payload.length);
  const view = new DataView(out.buffer);
  out[0] = 1;
  out[1] = 4;
  view.setBigUint64(4, sequence);
  view.setBigInt64(12, 1_000_000_000n);
  view.setUint32(20, width);
  view.setUint32(24, height);
  view.setUint32(28, payload.length);
  out.set(payload, 32);
  return out.buffer;
}

function end(code: string): ArrayBuffer {
  const bytes = [...new TextEncoder().encode(code)];
  const p = new Uint8Array(4 + bytes.length);
  new DataView(p.buffer).setUint16(2, bytes.length);
  p.set(bytes, 4);
  return header(3, 2n, p);
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const me = "u_alice";
const token = `${enc({ alg: "HS256" })}.${enc({ sub: me, username: "alice", roles: ["dba"], exp: 9999999999 })}.sig`;
const inAnHour = new Date(Date.now() + 3_600_000).toISOString().replace(/\.\d+Z$/, "Z");
const soon = new Date(Date.now() + 30_000).toISOString();

const session = (id: string, over: Record<string, unknown> = {}) => ({
  id, status: "active", protocol: "rdp", requestedBy: me, privilegedAccountId: "acc_win",
  justification: `ticket ${id}`, breakGlass: false, expiresAt: inAnHour, ...over,
});
const attachId = "a".repeat(32);
const attach = (id: string, protocol = "rdp") => ({ protocol, attach: `/sessions/${id}/screen`, attachId, expiresAt: soon });
// What the Gateway answers to the ticket request of that attach.
const attachTicket = (over: Record<string, unknown> = {}) => ({ ticket: "t".repeat(43), attachId, protocol: "rdp", channel: "screen", expiresAt: new Date(Date.now() + 20_000).toISOString(), ...over });

async function openSessions(sessions: unknown[], routes: Record<string, Answer | Answer[]> = {}) {
  const fake = fakeApi({
    "POST /auth/login": { body: { accessToken: token } },
    "GET /me/accounts": { body: { accounts: [{ id: "acc_win", name: "Serveur Windows", protocol: "rdp", approvalRequired: false }], truncated: false } },
    "GET /me/sessions": { body: { sessions, next: "" } },
    ...Object.fromEntries(["s1", "s2"].map((id) => [`POST /sessions/${id}/attach-ticket`, { body: attachTicket() }])),
    ...routes,
  });
  render(<App api={fake.api} />);
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  await screen.findByText(/1 compte utilisable/);
  fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Sessions"));
  await screen.findByRole("heading", { name: "Mes sessions" });
  await waitFor(() => expect(screen.queryAllByRole("row").length).toBeGreaterThan(1));
  return fake;
}

// The socket opens in an effect, after the commit that shows "Connexion à la cible…": wait for it.
async function socketOpened(count = 1): Promise<FakeSocket> {
  await waitFor(() => expect(FakeSocket.opened).toHaveLength(count));
  return FakeSocket.opened[count - 1];
}

const connects = (calls: Call[]) => calls.filter((c) => c.method === "POST" && c.path.endsWith("/connect"));
const openButton = (name = "Serveur Windows") => screen.queryByRole("button", { name: `Ouvrir l'écran de la session sur ${name}` });

describe("User Portal — UP-05, the screen of a session (ADR-0162)", () => {
  it("shows the resolution and exact screen-message bytes received by this browser", async () => {
    const socket = new FakeSocket("ws://localhost/sessions/s1/screen", "openbastion.screen.v1");
    const deps = {
      open: () => socket,
      decode: async () => ({ width: 1, height: 1, close: vi.fn() }) as unknown as ImageBitmap,
      draw: vi.fn(),
      patch: vi.fn(),
    };
    render(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={vi.fn()} onClose={vi.fn()} deps={deps}
      hud={{ account: "Serveur Windows", protocol: "rdp", expiresAt: inAnHour, onTerminate: vi.fn() }} />);
    await waitFor(() => expect(socket.onmessage).not.toBeNull());
    socket.receive(hello("s1", "rdp"));
    socket.receive(screenFrame(1n, 1024, 768));
    await waitFor(() => expect(screen.getByText("1024 × 768 · 1 image · 42 o reçus par le navigateur")).toBeTruthy());
    await new Promise((resolve) => setTimeout(resolve, 1_010));
    socket.receive(screenDelta(2n, 1024, 768));
    await waitFor(() => expect(screen.getByText("1024 × 768 · 2 images · 106 o reçus par le navigateur")).toBeTruthy());
    expect(deps.draw).toHaveBeenCalledTimes(1);
    expect(deps.patch).toHaveBeenCalledTimes(1);
  });

  it("draws the screen and its canvas from their own utilities, at its size or its own (ADR-0167, family 39)", async () => {
    const socket = new FakeSocket("ws://localhost/sessions/s1/screen", "openbastion.screen.v1");
    const deps = { open: () => socket, decode: vi.fn(), draw: vi.fn(), patch: vi.fn() };
    render(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={vi.fn()} onClose={vi.fn()} deps={deps as never}
      hud={{ account: "Serveur Windows", protocol: "rdp", expiresAt: inAnHour, onTerminate: vi.fn() }} />);
    const canvas = document.querySelector("canvas.screen-canvas")! as HTMLCanvasElement;
    const root = canvas.parentElement!;
    for (const utility of remoteScreenClass.split(" ")) expect(root.classList.contains(utility)).toBe(true);
    for (const utility of remoteScreenCanvasClass.split(" ")) expect(canvas.classList.contains(utility)).toBe(true);
    expect(root.classList.contains(remoteScreenActualClass)).toBe(false);
    for (const old of ["screen-display-actual", "screen-canvas-actual"]) {
      expect(root.classList.contains(old)).toBe(false);
      expect(canvas.classList.contains(old)).toBe(false);
    }

    fireEvent.click(screen.getByRole("button", { name: "Taille réelle 1:1" }));
    expect(root.classList.contains(remoteScreenActualClass)).toBe(true);
    // cn drops the limits the frame at its own size replaces, instead of a rule winning by its place.
    expect(canvas.className).toBe(cn(remoteScreenCanvasClass, remoteScreenCanvasActualClass));
    for (const utility of remoteScreenCanvasActualClass.split(" ")) expect(canvas.classList.contains(utility)).toBe(true);
    for (const replaced of ["max-w-full", "max-h-[calc(100vh-10rem)]"]) expect(canvas.classList.contains(replaced)).toBe(false);
  });

  it("fills the display from the screen root's own utilities, which keeps its screen class (ADR-0167, family 35)", async () => {
    const socket = new FakeSocket("ws://localhost/sessions/s1/screen", "openbastion.screen.v1");
    const deps = { open: () => socket, decode: vi.fn(), draw: vi.fn(), patch: vi.fn() };
    render(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={vi.fn()} onClose={vi.fn()} deps={deps as never}
      hud={{ account: "Serveur Windows", protocol: "rdp", expiresAt: inAnHour, onTerminate: vi.fn() }} />);
    const root = document.querySelector("canvas.screen-canvas")!.parentElement!;
    expect(root.classList.contains("screen")).toBe(true);
    for (const utility of remoteScreenFullscreenClass.split(" ")) expect(root.classList.contains(utility)).toBe(true);
  });

  it("draws the floating controls from their parts' own utilities, the pin told apart by data-hud (ADR-0167, family 37)", async () => {
    const socket = new FakeSocket("ws://localhost/sessions/s1/screen", "openbastion.screen.v1");
    const deps = { open: () => socket, decode: async () => ({ width: 1, height: 1, close: vi.fn() }) as unknown as ImageBitmap, draw: vi.fn(), patch: vi.fn() };
    render(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={vi.fn()} onClose={vi.fn()} deps={deps}
      hud={{ account: "Serveur Windows", protocol: "rdp", expiresAt: inAnHour, onTerminate: vi.fn() }} />);
    await waitFor(() => expect(socket.onmessage).not.toBeNull());
    socket.receive(hello("s1", "rdp"));
    socket.receive(screenFrame(1n, 1024, 768));
    const has = (el: Element, classes: string) => { for (const utility of classes.split(" ")) expect(el.classList.contains(utility), `${utility} on ${el.tagName}`).toBe(true); };
    const hud = screen.getByLabelText("Serveur Windows · RDP");
    has(hud, remoteScreenHudClass);
    // The state the parts fold away from: a class the screen toggles, read by their variants.
    expect(hud.classList.contains("is-visible")).toBe(true);
    const main = hud.firstElementChild!;
    has(main, remoteScreenHudMainClass);
    const pin = main.querySelector("[data-hud=pin]")!;
    expect(pin.getAttribute("aria-pressed")).toBe("false");
    expect(main.querySelectorAll("[data-hud=pin]")).toHaveLength(1);
    has(main.children[1], remoteScreenHudIdentityClass);
    has(main.children[2], remoteScreenHudRecordedClass);
    has(main.children[3], remoteScreenHudRemainingClass);
    has(await screen.findByText(/1024 × 768/), remoteScreenHudMetricsClass);
    fireEvent.click(screen.getByRole("button", { name: portalText.screen.hud!.input }));
    has(screen.getByRole("group", { name: portalText.screen.hud!.input }), remoteScreenHudPanelClass);
    fireEvent.click(screen.getByRole("button", { name: portalText.screen.hud!.terminateLabel }));
    has(screen.getByRole("group", { name: portalText.screen.hud!.confirmTerminate }), remoteScreenHudPanelClass);
    // No part keeps a class of the rules it left (styles.css, `.screen-hud*`).
    for (const el of hud.querySelectorAll("*")) expect(el.getAttribute("class") ?? "").not.toMatch(/(^| )screen-(hud|toolbar)/);
  });

  it("lays the fallback toolbar out from its own utility when the screen has no floating controls (ADR-0167, family 37)", () => {
    const socket = new FakeSocket("ws://localhost/sessions/s1/screen", "openbastion.screen.v1");
    const deps = { open: () => socket, decode: vi.fn(), draw: vi.fn(), patch: vi.fn() };
    render(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={vi.fn()} onClose={vi.fn()} deps={deps as never} />);
    const toolbar = screen.getByRole("button", { name: portalText.screen.close }).parentElement!.parentElement!;
    expect(toolbar.getAttribute("class")).toBe(remoteScreenToolbarFallbackClass);
  });

  it("keeps shell shortcuts inside the remote screen keyboard", async () => {
    await openSessions([session("s1")], { "POST /sessions/s1/connect": { body: attach("s1") } });
    fireEvent.click(openButton()!);
    const socket = await socketOpened();
    socket.receive(hello("s1", "rdp"));
    await waitFor(() => expect(document.querySelector("canvas.screen-canvas")).not.toBeNull());
    const canvas = document.querySelector("canvas.screen-canvas")!;
    expect(fireEvent.keyDown(canvas, { key: "k", code: "KeyK", ctrlKey: true })).toBe(false);
    expect(fireEvent.keyDown(canvas, { key: "k", code: "KeyK", metaKey: true })).toBe(false);
    expect(fireEvent.keyDown(canvas, { key: "2", code: "Digit2", altKey: true, shiftKey: true })).toBe(false);
    expect(socket.sent).toHaveLength(3); // All key-downs are sent to the RDP target, not the shell.
  });

  it("offers the screen for an active RDP or VNC session only", async () => {
    await openSessions([
      session("s1"),
      session("s2", { protocol: "vnc", privilegedAccountId: "acc_vnc" }),
      session("s3", { protocol: "ssh", privilegedAccountId: "acc_ssh" }),
      session("s4", { status: "terminated" }),
    ]);
    const [rdp, vnc, ssh, ended] = screen.queryAllByRole("row").slice(1);
    expect(within(rdp).getByRole("button", { name: /Ouvrir l'écran/ })).toBeTruthy();
    expect(within(vnc).getByRole("button", { name: "Ouvrir l'écran de la session sur acc_vnc" })).toBeTruthy();
    expect(within(ssh).queryByRole("button", { name: /Ouvrir l'écran/ })).toBeNull();
    expect(within(ssh).getByRole("button", { name: /Se connecter/ })).toBeTruthy();
    expect(within(rdp).queryByRole("button", { name: /Se connecter/ })).toBeNull();
    expect(within(ended).queryByRole("button", { name: /Ouvrir l'écran|Se connecter|Terminer la session/ })).toBeNull();
  });

  it("offers nothing for a protocol that is neither SSH nor a screen", async () => {
    await openSessions([session("s1", { protocol: "postgresql" })]);
    const [row] = screen.queryAllByRole("row").slice(1);
    expect(within(row).queryByRole("button", { name: /Ouvrir l'écran|Se connecter/ })).toBeNull();
    expect(within(row).getByRole("button", { name: /Terminer/ })).toBeTruthy();
  });

  it("takes an SSH ticket away when a screen opens", async () => {
    await openSessions([session("s1"), session("s2", { protocol: "ssh", privilegedAccountId: "acc_ssh" })], {
      "POST /sessions/s2/connect": { body: { protocol: "ssh", proxyEndpoint: "localhost:2222", ticket: "one-time", expiresAt: inAnHour } },
      "POST /sessions/s1/connect": { body: attach("s1") },
    });
    fireEvent.click(screen.getByRole("button", { name: "Se connecter à la session sur acc_ssh" }));
    await screen.findByRole("region", { name: "Connexion SSH" });
    fireEvent.click(openButton()!);
    await socketOpened();
    expect(screen.queryByRole("region", { name: "Connexion SSH" })).toBeNull();
    expect(screen.queryByText("one-time")).toBeNull();
  });

  it("opens the screen on this session's own attach: the calls of the attach are the only ones that keep a cookie", async () => {
    const { calls } = await openSessions([session("s1")], { "POST /sessions/s1/connect": { body: attach("s1") } });
    fireEvent.click(openButton()!);
    await screen.findByRole("tab", { name: /Serveur Windows/ });
    await socketOpened();
    expect(connects(calls)).toEqual([{ method: "POST", path: "/sessions/s1/connect", credentials: "same-origin", body: undefined }]);
    // Every call but the two of the attach leaves cookies out (ADR-0075 § 6, ADR-0201).
    expect(calls.filter((c) => !/\/(connect|attach-ticket)$/.test(c.path)).every((c) => c.credentials === "omit")).toBe(true);
    expect(FakeSocket.opened).toHaveLength(1);
    expect(FakeSocket.opened[0].url).toBe(`ws://${window.location.host}/sessions/s1/screen`);
    expect(FakeSocket.opened[0].protocol).toBe("openbastion.screen.v1");
    // In the portal's words.
    expect(screen.getByText("Connexion à la cible…", { selector: "[data-slot=alert]" })).toBeTruthy();
    FakeSocket.opened[0].receive(hello("s1", "rdp"));
    expect(screen.getByText("Connecté. En attente de la première image enregistrée…")).toBeTruthy();
    expect(screen.getByText("Enregistrée")).toBeTruthy();
    expect(screen.getByText("Serveur Windows", { selector: "strong" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Saisie" }));
    expect(screen.getByRole("button", { name: "Ctrl+Alt+Suppr" })).toBeTruthy();
    // No file transfer by a screen (ADR-0170): said, rather than left for the user to look for.
    expect(screen.getByText(/Pas de transfert de fichiers par un écran RDP ou VNC/)).toBeTruthy();
    expect(screen.queryByText(/sftp|scp|rsync/)).toBeNull();
  });

  it("keeps the connected screen above route changes and marks a hidden screen as recording", async () => {
    await openSessions([session("s1"), session("s2", { privilegedAccountId: "acc_win_2" })], {
      "POST /sessions/s1/connect": { body: attach("s1") },
      "POST /sessions/s2/connect": { body: attach("s2") },
    });
    const buttons = screen.getAllByRole("button", { name: /Ouvrir l'écran/ });
    fireEvent.click(buttons[0]);
    await socketOpened();
    FakeSocket.opened[0].receive(hello("s1", "rdp"));
    fireEvent.click(screen.getAllByRole("button", { name: /Ouvrir l'écran/ })[1]);
    await waitFor(() => expect(FakeSocket.opened).toHaveLength(2));
    FakeSocket.opened[1].receive(hello("s2", "rdp"));
    expect(screen.getByRole("tab", { name: /Serveur Windows/ }).getAttribute("data-phase")).toBe("live");
    expect(screen.getByText(/Enregistrée en arrière-plan/)).toBeTruthy();
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Accueil"));
    expect(screen.getByRole("tab", { name: /Serveur Windows/ })).toBeTruthy();
    expect(FakeSocket.opened[0].closed).toBe(false);
    expect(FakeSocket.opened[1].closed).toBe(false);
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Sessions"));
    expect(screen.getAllByRole("tab")).toHaveLength(2);
  });

  it("closes every remote screen when the operator signs out", async () => {
    await openSessions([session("s1")], { "POST /sessions/s1/connect": { body: attach("s1") } });
    fireEvent.click(openButton()!);
    await socketOpened();
    FakeSocket.opened[0].receive(hello("s1", "rdp"));
    fireEvent.click(screen.getByRole("button", { name: "Se déconnecter" }));
    await waitFor(() => expect(FakeSocket.opened[0].closed).toBe(true));
    expect(screen.queryByRole("tab", { name: /Serveur Windows/ })).toBeNull();
  });

  it("says why the screen ended, and reopens it only on a click", async () => {
    const { calls } = await openSessions([session("s1")], {
      "POST /sessions/s1/connect": [{ body: attach("s1") }, { body: attach("s1") }],
    });
    fireEvent.click(openButton()!);
    await socketOpened();
    FakeSocket.opened[0].receive(hello("s1", "rdp"));
    FakeSocket.opened[0].receive(end("pin_mismatch"));
    expect(screen.getByText(/n'a pas présenté le certificat attendu : aucun secret n'a été envoyé/)).toBeTruthy();
    expect(FakeSocket.opened[0].closed).toBe(true);
    await new Promise((r) => setTimeout(r, 50));
    expect(connects(calls)).toHaveLength(1);
    expect(FakeSocket.opened).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Rouvrir l'écran" }));
    await waitFor(() => expect(FakeSocket.opened).toHaveLength(2));
    expect(connects(calls)).toHaveLength(2);
    expect(screen.getByText("Connexion à la cible…", { selector: "[data-slot=alert]" })).toBeTruthy();
  });

  it("says an unknown end in its own words, never the proxy's text", async () => {
    await openSessions([session("s1")], { "POST /sessions/s1/connect": { body: attach("s1") } });
    fireEvent.click(openButton()!);
    await socketOpened();
    FakeSocket.opened[0].receive(hello("s1", "rdp"));
    FakeSocket.opened[0].receive(end("<b>stack trace</b>"));
    expect(screen.getByText("La session s'est arrêtée.")).toBeTruthy();
    expect(screen.queryByText(/stack trace/)).toBeNull();
  });

  it("opens nothing on an attach that is not this session's", async () => {
    for (const body of [
      attach("s2"),
      { ...attach("s1"), attach: "https://evil.test/sessions/s1/screen" },
      { ...attach("s1"), attach: "/sessions/s1/screen?ticket=x" },
      { ...attach("s1"), protocol: "vnc" },
      { ...attach("s1"), ticket: "leaked" },
      { protocol: "ssh", proxyEndpoint: "bastion:2222", ticket: "t", expiresAt: soon },
    ]) {
      FakeSocket.opened = [];
      const { calls } = await openSessions([session("s1")], { "POST /sessions/s1/connect": { body } });
      fireEvent.click(openButton()!);
      expect(await screen.findByText("Le serveur a répondu sans rattachement d'écran lisible : aucun écran n'est ouvert.")).toBeTruthy();
      expect(connects(calls)).toHaveLength(1);
      expect(FakeSocket.opened).toHaveLength(0);
      expect(screen.queryByRole("tab", { name: /Serveur Windows/ })).toBeNull();
      document.body.innerHTML = "";
    }
  });

  it("says a refusal in the portal's words and opens nothing", async () => {
    await openSessions([session("s1")], { "POST /sessions/s1/connect": { status: 409, body: { message: "internal detail" } } });
    fireEvent.click(openButton()!);
    expect(await screen.findByText(/Cette session ne peut pas être connectée dans son état/)).toBeTruthy();
    expect(screen.queryByText(/internal detail/)).toBeNull();
    expect(FakeSocket.opened).toHaveLength(0);
  });

  it("sends one request for a double click", async () => {
    const { calls } = await openSessions([session("s1")], { "POST /sessions/s1/connect": [{ body: attach("s1") }, { body: attach("s1") }] });
    const b = openButton()!;
    act(() => { b.click(); b.click(); });
    await socketOpened();
    expect(connects(calls)).toHaveLength(1);
    expect(FakeSocket.opened).toHaveLength(1);
  });

  it("does not offer the paste of a secret, even when the proxy offers its key", async () => {
    await openSessions([session("s1")], { "POST /sessions/s1/connect": { body: attach("s1") } });
    fireEvent.click(openButton()!);
    await socketOpened();
    FakeSocket.opened[0].receive(hello("s1", "rdp", true));
    expect(screen.getByText("Connecté. En attente de la première image enregistrée…")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /mot de passe/i })).toBeNull();
  });

  it("keeps recording status visible in the HUD and requires confirmation to terminate", async () => {
    const { calls } = await openSessions([session("s1")], {
      "POST /sessions/s1/connect": { body: attach("s1") },
      "DELETE /sessions/s1": { body: session("s1", { status: "terminated" }) },
    });
    fireEvent.click(openButton()!);
    await socketOpened();
    FakeSocket.opened[0].receive(hello("s1", "rdp"));
    expect(screen.getByText("Enregistrée")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Terminer la session distante" }));
    expect(calls.filter((call) => call.method === "DELETE")).toHaveLength(0);
    expect(screen.getByRole("group", { name: /Confirmer la terminaison de cette session/ })).toBeTruthy();
    fireEvent.click(within(screen.getByRole("group", { name: /Confirmer la terminaison de cette session/ })).getByRole("button", { name: "Terminer la session" }));
    await screen.findByText("La session s1 est terminée.");
    expect(calls.filter((call) => call.method === "DELETE")).toHaveLength(1);
  });

  it("closes the screen when its session is terminated", async () => {
    await openSessions([session("s1")], {
      "POST /sessions/s1/connect": { body: attach("s1") },
      "DELETE /sessions/s1": { body: session("s1", { status: "terminated" }) },
    });
    fireEvent.click(openButton()!);
    await socketOpened();
    fireEvent.click(screen.getByRole("button", { name: "Terminer la session sur Serveur Windows" }));
    fireEvent.click(screen.getByRole("button", { name: "Terminer la session" }));
    await screen.findByText("La session s1 est terminée.");
    expect(screen.queryByRole("tab", { name: /Serveur Windows/ })).toBeNull();
    // React runs the ScreenView effect cleanup as the committed removal is flushed. Wait for the
    // socket side effect as well as the notice: the notice and passive cleanup need not be observed
    // in the same scheduler turn on a loaded CI runner.
    await waitFor(() => expect(FakeSocket.opened[0].closed).toBe(true));
  });

  it("closes the screen on request", async () => {
    await openSessions([session("s1")], { "POST /sessions/s1/connect": { body: attach("s1") } });
    fireEvent.click(openButton()!);
    await socketOpened();
    fireEvent.click(screen.getByRole("button", { name: "Fermer l'écran" }));
    expect(screen.queryByRole("tab", { name: /Serveur Windows/ })).toBeNull();
    expect(FakeSocket.opened[0].closed).toBe(true);
  });
});

describe("ScreenView multi-screen ownership", () => {
  it("does not resize or accept keyboard input while hidden, then resizes on activation", async () => {
    const measure = vi.fn(() => ({ width: 900, height: 600 }));
    const deps = {
      open: (url: string, protocol: string) => new FakeSocket(url, protocol),
      decode: vi.fn(),
      draw: vi.fn(),
      patch: vi.fn(),
      measure,
    };
    const view = render(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={() => undefined} onClose={() => undefined} deps={deps} active={false} />);
    await waitFor(() => expect(FakeSocket.opened).toHaveLength(1));
    const socket = FakeSocket.opened[0];
    socket.receive(hello("s1", "rdp", false, true));
    expect(measure).not.toHaveBeenCalled();
    const canvas = view.container.querySelector("canvas")!;
    expect(canvas.tabIndex).toBe(-1);
    const sentBefore = socket.sent.length;
    fireEvent.keyDown(canvas, { key: "a", code: "KeyA" });
    expect(socket.sent).toHaveLength(sentBefore);

    view.rerender(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={() => undefined} onClose={() => undefined} deps={deps} active />);
    await waitFor(() => expect(measure).toHaveBeenCalledTimes(1));
    view.rerender(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={() => undefined} onClose={() => undefined} deps={deps} active={false} />);
    fireEvent(window, new Event("resize"));
    await new Promise((resolve) => setTimeout(resolve, 550));
    expect(measure).toHaveBeenCalledTimes(1);
    view.rerender(<ScreenView attach="/sessions/s1/screen" text={portalText.screen} onReconnect={() => undefined} onClose={() => undefined} deps={deps} active />);
    await waitFor(() => expect(measure).toHaveBeenCalledTimes(2));
  });
});

describe("validScreenAttach", () => {
  const s = { id: "s 1", protocol: "vnc" };
  const ok = { protocol: "vnc", attach: "/sessions/s%201/screen", attachId, expiresAt: soon };
  it("reads this session's attach, its identifier escaped once", () => {
    expect(validScreenAttach(ok, s)).toEqual(ok);
  });
  it("refuses anything else", () => {
    for (const bad of [
      null, [], "x",
      { ...ok, attach: "/sessions/s 1/screen/../../auth" },
      { ...ok, attach: "/sessions/s%25201/screen" },
      { ...ok, attach: "//evil.test/sessions/s%201/screen" },
      { ...ok, attach: "/sessions/s%201/screen#x" },
      { ...ok, attach: "/sessions/%E0%A4%A/screen" },
      { ...ok, protocol: "rdp" },
      { ...ok, expiresAt: "tomorrow" },
      { ...ok, attach: 1 },
      { protocol: ok.protocol, attach: ok.attach },
      { ...ok, attachId: undefined },
      { ...ok, attachId: "short" },
      { protocol: ok.protocol, attach: ok.attach, expiresAt: ok.expiresAt },
    ]) {
      expect(validScreenAttach(bad, s), JSON.stringify(bad)).toBeNull();
    }
  });
});

describe("validScreenAttachTicket (ADR-0201)", () => {
  const now = Date.now();
  const of = { attachId, protocol: "rdp" as const };
  const ok = { ticket: "t".repeat(43), attachId, protocol: "rdp", channel: "screen", expiresAt: new Date(now + 20_000).toISOString() };
  it("reads the ticket of that very attach", () => {
    expect(validScreenAttachTicket(ok, of, now)).toBe(ok.ticket);
  });
  it("refuses anything else", () => {
    for (const bad of [
      null, [], "x",
      { ...ok, channel: "terminal" },
      { ...ok, protocol: "vnc" },
      { ...ok, attachId: "b".repeat(32) },
      { ...ok, ticket: "short" },
      { ...ok, ticket: `${"t".repeat(42)}"` },
      { ...ok, expiresAt: new Date(now - 1).toISOString() },
      { ...ok, expiresAt: new Date(now + 31_000).toISOString() },
      { ...ok, proxy: "https://proxy" },
    ]) expect(validScreenAttachTicket(bad, of, now), JSON.stringify(bad)).toBeNull();
  });
});

describe("User Portal — the screen's first message (ADR-0201)", () => {
  const routes = (ticket: Answer) => ({ "POST /sessions/s1/connect": { body: attach("s1") }, "POST /sessions/s1/attach-ticket": ticket });

  it("asks for the ticket, then opens the socket and says it as its first message", async () => {
    const { calls } = await openSessions([session("s1")], routes({ body: attachTicket() }));
    fireEvent.click(openButton()!);
    const socket = await socketOpened();
    expect(calls.filter((c) => c.path.endsWith("/attach-ticket"))).toEqual([
      { method: "POST", path: "/sessions/s1/attach-ticket", credentials: "same-origin", body: JSON.stringify({ attachId }) },
    ]);
    expect(socket.url).not.toContain("t".repeat(43));
    expect(socket.sent).toEqual([]);
    socket.opened();
    expect(socket.sent).toEqual([JSON.stringify({ type: "attach", ticket: "t".repeat(43) })]);
    expect(document.body.innerHTML).not.toContain("t".repeat(43));
  });

  it("opens no socket when the ticket is refused or is not this attach's", async () => {
    for (const ticket of [{ status: 401 }, { status: 429 }, { body: attachTicket({ attachId: "b".repeat(32) }) }, { body: attachTicket({ channel: "terminal" }) }]) {
      FakeSocket.opened = [];
      await openSessions([session("s1")], routes(ticket));
      fireEvent.click(openButton()!);
      expect(await screen.findByRole("button", { name: portalText.screen.reconnect })).toBeTruthy();
      expect(FakeSocket.opened).toHaveLength(0);
      cleanup();
    }
  });

  it("opens no socket once closed while the ticket was being asked for, and asks once under StrictMode", async () => {
    const open = vi.fn(() => new FakeSocket("ws://localhost/sessions/s1/screen", "openbastion.screen.v1"));
    const deps = { open, decode: async () => ({}) as ImageBitmap, draw: () => undefined, patch: () => undefined };
    let answer!: (ticket: string) => void;
    const ask = vi.fn(() => new Promise<string>((resolve) => { answer = resolve; }));
    const show = () => render(<StrictMode><ScreenView attach="/sessions/s1/screen" requestTicket={ask} text={portalText.screen} onReconnect={vi.fn()} onClose={vi.fn()} deps={deps as never} /></StrictMode>);
    const view = show();
    await waitFor(() => expect(ask).toHaveBeenCalledTimes(1));
    view.unmount();
    await act(async () => answer("t".repeat(43)));
    expect(open).not.toHaveBeenCalled();
    show();
    await waitFor(() => expect(ask).toHaveBeenCalledTimes(2));
    await act(async () => answer("t".repeat(43)));
    expect(open).toHaveBeenCalledTimes(1);
  });
});
