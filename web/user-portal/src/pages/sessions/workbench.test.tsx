import { StrictMode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { isWorkbenchProtocol as known } from "@openbastion/workbench";
import { Api } from "../../shared/api";
import { WorkbenchView } from "./WorkbenchView";
import { isWorkbenchProtocol } from "./sessions";

// ADR-0237: the portal gives the shared workbench a connection of the person's own session.

const session = { id: "sess_1", status: "active", protocol: "postgresql", requestedBy: "alice", privilegedAccountId: "acc_db", justification: "j", breakGlass: false, createdAt: "2026-12-26T10:00:00Z", expiresAt: "2030-01-01T00:00:00Z" };
const attach = { attach: "/sessions/sess_1/workbench", attachId: "a".repeat(32), channel: "workbench", protocol: "postgresql", expiresAt: "2030-01-01T00:00:00Z" };

class FakeSocket {
  static opened: FakeSocket[] = [];
  sent: string[] = [];
  onopen: (() => void) | null = null;
  close = vi.fn();
  constructor(public url: string, public protocol: string) { FakeSocket.opened.push(this); }
  send(data: string) { this.sent.push(data); }
}
beforeEach(() => { FakeSocket.opened = []; vi.stubGlobal("WebSocket", FakeSocket); });
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

function show(own: object, connect: { status?: number; body: unknown } = { body: attach }) {
  const calls: [string, string, RequestCredentials | undefined][] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    calls.push([method, input, init?.credentials]);
    if (input.endsWith("/connect")) return new Response(JSON.stringify(connect.body), { status: connect.status ?? 200 });
    if (input.endsWith("/attach-ticket")) return new Response(JSON.stringify({ attachId: attach.attachId, channel: "workbench", protocol: "postgresql", ticket: "t".repeat(43), expiresAt: new Date(Date.now() + 20_000).toISOString() }), { status: 200 });
    return new Response(JSON.stringify(own), { status: 200 });
  });
  render(<StrictMode><WorkbenchView api={api} sessionId="sess_1" requester="alice" accountNames={new Map([["acc_db", "Ventes"]])} onClose={vi.fn()} /></StrictMode>);
  return calls;
}

describe("the portal's workbench page", () => {
  it("knows the same databases as the shared workbench", () => {
    for (const p of ["postgresql", "ssh", "rdp", "vnc", "mysql", "redis", "mongodb", "sqlserver", "oracle", "toString"]) expect(isWorkbenchProtocol(p), p).toBe(known(p));
  });

  it("asks for a connection with the cookie, then says the ticket first and never in the address", async () => {
    const calls = show(session);
    await waitFor(() => expect(FakeSocket.opened.length).toBeGreaterThan(0));
    const socket = FakeSocket.opened.at(-1)!;
    expect(socket.url).toBe("ws://localhost:3000/sessions/sess_1/workbench");
    expect(socket.protocol).toBe("openbastion.workbench.v1");
    socket.onopen!();
    expect(socket.sent.map((m) => JSON.parse(m))).toEqual([{ type: "attach", ticket: "t".repeat(43) }]);
    expect(screen.getByText(/Ventes/)).toBeTruthy();
    for (const [method, path, credentials] of calls) expect(credentials, path).toBe(method === "POST" ? "same-origin" : "omit");
  });

  it("opens nothing for a session that is over, or that is somebody else's", async () => {
    let calls = show({ ...session, status: "terminated" });
    await screen.findByText(/n'est plus active/);
    expect(calls.every(([method]) => method === "GET")).toBe(true);
    cleanup();
    calls = show({ ...session, requestedBy: "bob" });
    await screen.findByRole("alert");
    expect(calls.every(([method]) => method === "GET")).toBe(true);
  });

  it("says a refusal in the portal's words, and opens no socket", async () => {
    show(session, { status: 503, body: "db-proxy at 10.0.0.4 is down" });
    await screen.findByText(/Ouvrir une nouvelle connexion/);
    expect(document.body.textContent).not.toContain("10.0.0.4");
    expect(FakeSocket.opened).toHaveLength(0);
  });
});
