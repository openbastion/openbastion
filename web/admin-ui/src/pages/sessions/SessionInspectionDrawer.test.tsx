import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { SessionInspectionDrawer } from "./SessionInspectionDrawer";

const session = {
  id: "sess_inspect", status: "active", protocol: "ssh", requestedBy: "alice",
  privilegedAccountId: "acc_prod", justification: "maintenance window", breakGlass: true,
  createdAt: "2026-12-13T10:00:00Z", expiresAt: "2026-12-13T11:00:00Z", ticket: "CHG-42",
  approvalRequired: true, decidedBy: "manager_1", decidedAt: "2026-12-13T09:55:00Z",
};

const commands = {
  sessionId: "sess_inspect", page: 1, pageSize: 20, totalEntries: 21,
  entries: [{ timestamp: "2026-12-13T10:01:00Z", command: "whoami" }],
};

function renderDrawer(routes: Record<string, { status?: number; body?: unknown }>, recordingRead: boolean) {
  const { api, calls } = fakeApi(routes);
  const onClose = vi.fn();
  const onOpenScreen = vi.fn();
  const onTerminate = vi.fn();
  const onConflict = vi.fn(async () => undefined);
  const onOpenRecording = vi.fn();
  const onOpenAlerts = vi.fn();
  render(
    <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { "recordings.read": recordingRead })}>
      <SignedInContext.Provider value={{ api, who: { sub: "alice", username: "alice", roles: [], exp: 9999999999 }, signOut: () => undefined }}>
        <SessionInspectionDrawer
          sessionId="sess_inspect"
          onClose={onClose}
          onOpenScreen={onOpenScreen} onOpenWorkbench={vi.fn()} onOpenTerminal={vi.fn()}
          onTerminate={onTerminate}
          onConflict={onConflict}
          onOpenRecording={onOpenRecording}
          onOpenAlerts={onOpenAlerts}
          onOpenReviews={vi.fn()}
        />
      </SignedInContext.Provider>
    </CapabilitiesContext.Provider>,
  );
  return { api, calls, onClose, onOpenScreen, onTerminate, onConflict, onOpenRecording, onOpenAlerts };
}

describe("Session inspection drawer (ADR-0198 increment 2)", () => {
  it("loads session detail once on open and shows the four inspection tabs", async () => {
    const { calls } = renderDrawer({ "GET /sessions/sess_inspect": { body: session }, "GET /directory/users": { body: { users: [{ id: "alice", displayName: "Alice A." }] } } }, true);
    expect(await screen.findByText("maintenance window")).toBeTruthy();
    expect(await screen.findByText("Alice A.")).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Résumé" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Activité" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Contrôle" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Sécurité" })).toBeTruthy();
    expect(calls.filter((call) => call.path === "/sessions/sess_inspect")).toHaveLength(1);
    expect(calls.some((call) => call.path.includes("/recording?"))).toBe(false);
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Contrôle" }), { button: 0 });
    expect(document.querySelector('[data-slot="form-actions"]')?.className).toContain("sticky");
  });

  it("keeps the inspection available and falls back to the stable requester ID when directory resolution is unavailable", async () => {
    renderDrawer({
      "GET /sessions/sess_inspect": { body: session },
      "GET /directory/users": { status: 503, body: "unavailable" },
    }, false);
    expect(await screen.findByText("maintenance window")).toBeTruthy();
    expect(await screen.findByText("alice")).toBeTruthy();
  });

  it("hides Activity without the recording capability and never requests the recording", async () => {
    const { calls } = renderDrawer({ "GET /sessions/sess_inspect": { body: session } }, false);
    expect(await screen.findByText("maintenance window")).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "Activité" })).toBeNull();
    expect(calls.some((call) => call.path === "/sessions/sess_inspect")).toBe(true);
    expect(calls.some((call) => call.path.startsWith("/directory/users?") )).toBe(true);
  });

  it("loads a timestamped 20-entry activity page only when selected and follows page numbers", async () => {
    const { calls } = renderDrawer({
      "GET /sessions/sess_inspect": { body: session },
      "GET /sessions/sess_inspect/recording?page=1&pageSize=20": { body: commands },
      "GET /sessions/sess_inspect/recording?page=2&pageSize=20": { body: { ...commands, page: 2, entries: [{ timestamp: "2026-12-13T10:02:00Z", command: "id" }] } },
    }, true);
    expect(await screen.findByText("maintenance window")).toBeTruthy();
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Activité" }), { button: 0 });
    expect(await screen.findByText("whoami")).toBeTruthy();
    expect(calls.some((call) => call.path.includes("/recording?page=1&pageSize=20"))).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Page suivante" }));
    expect(await screen.findByText("id")).toBeTruthy();
    expect(calls.some((call) => call.path.includes("/recording?page=2&pageSize=20"))).toBe(true);
  });

  it("shows an audited denial without retaining activity data", async () => {
    const { calls } = renderDrawer({
      "GET /sessions/sess_inspect": { body: session },
      "GET /sessions/sess_inspect/recording?page=1&pageSize=20": { status: 403, body: "forbidden" },
    }, true);
    expect(await screen.findByText("maintenance window")).toBeTruthy();
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Activité" }), { button: 0 });
    expect(await screen.findByText(/Ce refus est inscrit à l'audit/)).toBeTruthy();
    expect(screen.queryByText("whoami")).toBeNull();
    expect(calls.filter((call) => call.path.includes("/recording?")).length).toBe(1);
  });

  it("fails closed when the detail read is refused", async () => {
    renderDrawer({ "GET /sessions/sess_inspect": { status: 403, body: "forbidden" } }, true);
    expect(await screen.findByText(/Vous n'êtes pas autorisé à lire le détail/)).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "Contrôle" })).toBeNull();
  });
});
