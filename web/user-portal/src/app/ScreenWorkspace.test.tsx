import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { cn, mutedTextClass } from "@openbastion/ui";
import { Api } from "../shared/api";
import type { MySession } from "../pages/sessions/sessions";
import { ScreenWorkspaceProvider, useScreenWorkspace } from "./ScreenWorkspace";
import { screenWorkspaceClass, screenWorkspaceCountClass, screenWorkspaceHeaderClass, screenWorkspaceNoteClass, screenWorkspacePanelClass, screenWorkspaceTabClass, screenWorkspaceTabsClass } from "./screen-workspace-classes";

vi.mock("@openbastion/screen", () => ({
  ScreenView: ({ attach, active, onClose, hud }: { attach: string; active: boolean; onClose?: () => void; hud: { onTerminate: () => Promise<void> | void } }) => (
    <div data-testid={`screen-${attach.split("/")[2]}`} data-active={String(active)}>{onClose ? <button onClick={onClose}>close-screen</button> : null}<button onClick={() => void hud.onTerminate()}>terminate-screen</button></div>
  ),
}));

function session(id: string): MySession {
  return {
    id, status: "active", protocol: "rdp", requestedBy: "user-1", privilegedAccountId: `account-${id}`,
    justification: "maintenance", breakGlass: false, approvalRequired: false,
    expiresAt: "2027-01-01T00:00:00.000Z",
  };
}

function Controls({ items }: { items: MySession[] }) {
  const { openScreen, terminatedSessionIds } = useScreenWorkspace();
  return <div><output data-testid="terminated-ids">{[...terminatedSessionIds].join(",")}</output>{items.map((item) => <button key={item.id} onClick={() => void openScreen(item, `Server ${item.id}`)}>open-{item.id}</button>)}</div>;
}

function setup() {
  const calls: string[] = [];
  const api = new Api(async (input, init) => {
    calls.push(`${init?.method} ${input}`);
    const id = input.split("/")[2];
    return new Response(JSON.stringify({ protocol: "rdp", attach: `/sessions/${id}/screen`, attachId: "a".repeat(32), expiresAt: "2027-01-01T00:00:00.000Z" }), { status: 200 });
  });
  const items = [session("s1"), session("s2"), session("s3"), session("s4"), session("s5")];
  render(<ScreenWorkspaceProvider api={api}><Controls items={items} /></ScreenWorkspaceProvider>);
  return { calls, items };
}


function setupWithTakeover(initialStatus: "pending_consent" | "notification_required" | "active", over: Partial<MySession> = {}) {
  vi.stubEnv("VITE_SESSION_TAKEOVER_ENABLED", "true");
  const calls: string[] = [];
  let status: "pending_consent" | "notification_required" | "active" | "approved" | "ended" = initialStatus;
  const api = new Api(async (input, init) => {
    const path = String(input);
    const method = init?.method ?? "GET";
    calls.push(`${method} ${path}`);
    if (path.includes("/takeover-requests") && method === "GET") {
      return new Response(JSON.stringify({ request: {
        id: "tak-1", sessionId: "s1", adminUserId: "admin-1", requesterUserId: "user-1",
        status, consentMode: initialStatus === "notification_required" ? "notification_only" : "explicit",
        mode: "exclusive", justification: "Emergency maintenance", ticketReference: "INC-42", durationMinutes: 15,
      } }), { status: 200 });
    }
    if (path.endsWith("/decision") || path.endsWith("/notification-ack")) status = "approved";
    if (path.endsWith("/restore")) status = "ended";
    return new Response(JSON.stringify({ protocol: "rdp", attach: "/sessions/s1/screen", attachId: "a".repeat(32), expiresAt: "2027-01-01T00:00:00.000Z" }), { status: 200 });
  });
  render(<ScreenWorkspaceProvider api={api}><Controls items={[{ ...session("s1"), ...over }]} /></ScreenWorkspaceProvider>);
  return { calls };
}

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllEnvs(); });

describe("remote screen workspace (ADR-0197 increment 3)", () => {
  it("keeps up to four independent screens mounted and activates only the selected keyboard owner", async () => {
    const { calls } = setup();
    for (const id of ["s1", "s2", "s3", "s4"]) {
      fireEvent.click(screen.getByRole("button", { name: `open-${id}` }));
      await screen.findByTestId(`screen-s${id.slice(1)}`);
    }
    expect(screen.getByRole("heading", { name: /écran de la session sur Server s4|session screen on Server s4/i })).toBeTruthy();
    expect(screen.getAllByRole("tab")).toHaveLength(4);
    expect(calls).toHaveLength(4);
    expect(screen.getByTestId("screen-s1").getAttribute("data-active")).toBe("false");
    expect(screen.getByTestId("screen-s4").getAttribute("data-active")).toBe("true");

    fireEvent.click(screen.getByRole("tab", { name: /Server s2/ }));
    expect(screen.getByTestId("screen-s2").getAttribute("data-active")).toBe("true");
    expect(screen.getByTestId("screen-s4").getAttribute("data-active")).toBe("false");
  });

  it("draws the workspace, its tabs and panels from their own utilities, the panel keeping the name the browser test selects (ADR-0167, family 35)", async () => {
    setup();
    for (const id of ["s1", "s2"]) {
      fireEvent.click(screen.getByRole("button", { name: `open-${id}` }));
      await screen.findByTestId(`screen-${id}`);
    }
    const workspace = screen.getByRole("region", { name: /./ });
    expect(workspace.className).toBe(screenWorkspaceClass);
    expect(workspace.querySelector("header")!.className).toBe(screenWorkspaceHeaderClass);
    expect(screen.getByRole("tablist").className).toBe(screenWorkspaceTabsClass);
    for (const tab of screen.getAllByRole("tab")) expect(tab.parentElement!.className).toBe(screenWorkspaceTabClass);
    expect(screen.getByRole("tablist").nextElementSibling!.className).toBe(screenWorkspaceCountClass);
    const panels = screen.getAllByRole("tabpanel", { hidden: true });
    expect(panels).toHaveLength(2);
    for (const panel of panels) {
      expect(panel.className).toBe(screenWorkspacePanelClass);
      expect(panel.classList.contains("screen-workspace-panel")).toBe(true);
      expect(panel.querySelector("p")!.className).toBe(cn(mutedTextClass, screenWorkspaceNoteClass));
    }
  });

  it("rejects a fifth screen without creating another Gateway connection", async () => {
    const { calls } = setup();
    for (const id of ["s1", "s2", "s3", "s4"]) {
      fireEvent.click(screen.getByRole("button", { name: `open-${id}` }));
      await waitFor(() => expect(screen.getAllByRole("tab")).toHaveLength(Number(id.slice(1))));
    }
    fireEvent.click(screen.getByRole("button", { name: "open-s5" }));
    expect(await screen.findByText(/Quatre écrans sont déjà ouverts/)).toBeTruthy();
    expect(calls).toHaveLength(4);
    expect(screen.getAllByRole("tab")).toHaveLength(4);
  });

  it("reuses an existing tab instead of creating a second connection for the same session", async () => {
    const { calls } = setup();
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    await screen.findByRole("tab", { name: /Server s1/ });
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    expect(calls).toHaveLength(1);
    expect(screen.getAllByRole("tab")).toHaveLength(1);
  });

  it("terminates through the Gateway, closes the tab, and publishes the terminated session ID", async () => {
    const { calls } = setup();
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    await screen.findByRole("tab", { name: /Server s1/ });
    fireEvent.click(screen.getByRole("button", { name: "terminate-screen" }));
    await waitFor(() => expect(screen.getByTestId("terminated-ids").textContent).toBe("s1"));
    expect(screen.queryByRole("tab", { name: /Server s1/ })).toBeNull();
    expect(calls).toContain("DELETE /sessions/s1");
  });

  it("closes only the selected screen tab without terminating the session", async () => {
    const { calls } = setup();
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    await screen.findByRole("tab", { name: /Server s1/ });
    fireEvent.click(screen.getByRole("button", { name: "open-s2" }));
    await screen.findByRole("tab", { name: /Server s2/ });
    fireEvent.click(screen.getByRole("button", { name: "close-screen" }));
    expect(screen.queryByRole("tab", { name: /Server s2/ })).toBeNull();
    expect(screen.getByRole("tab", { name: /Server s1/ })).toBeTruthy();
    expect(screen.getByTestId("screen-s1").getAttribute("data-active")).toBe("true");
    expect(calls.some((call) => call.startsWith("DELETE "))).toBe(false);
  });

  it("keeps a non-dismissible requester banner visible and requires explicit consent", async () => {
    const { calls } = setupWithTakeover("pending_consent");
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    await screen.findByText(/Prise en main administrative/);
    expect(screen.getByText(/admin-1 demande une prise en main exclusive pendant 15 min/)).toBeTruthy();
    expect(screen.getByText("Emergency maintenance")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Autoriser" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Refuser" })).toBeTruthy();
    expect(screen.getByRole("button", { name: /Fermer l'écran de Server s1/ })).toHaveProperty("disabled", true);
    expect(screen.queryByRole("button", { name: "close-screen" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Autoriser" }));
    await screen.findByText(/Votre accord est enregistré/);
    expect(calls.some((call) => call.includes("/takeover-requests/tak-1/decision"))).toBe(true);
  });

  it("acknowledges a notification-only request only after rendering its persistent banner", async () => {
    const { calls } = setupWithTakeover("notification_required");
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    await screen.findByText(/Cette bannière reste visible/);
    await waitFor(() => expect(calls.some((call) => call.includes("/takeover-requests/tak-1/notification-ack"))).toBe(true));
    await screen.findByText(/La notification est enregistrée/);
  });

  it("shows the takeover to the person the session was opened for, and never one that names the administrator (ADR-0207)", async () => {
    setupWithTakeover("active", { requestedBy: "admin-1", onBehalfOf: "user-1" });
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    await screen.findByText(/L'administrateur est connecté/);
    cleanup();

    const { calls } = setupWithTakeover("active", { requestedBy: "user-1", onBehalfOf: "user-2" });
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    await waitFor(() => expect(calls.some((call) => call.includes("/takeover-requests"))).toBe(true));
    await screen.findByTestId("screen-s1");
    expect(screen.queryByText(/L'administrateur est connecté/)).toBeNull();
  });

  it("lets the requester restore control and shows the server-confirmed terminal state", async () => {
    const { calls } = setupWithTakeover("active");
    fireEvent.click(screen.getByRole("button", { name: "open-s1" }));
    await screen.findByText(/L'administrateur est connecté/);
    fireEvent.click(screen.getByRole("button", { name: "Restituer le contrôle maintenant" }));
    await screen.findByText(/La prise en main est terminée/);
    expect(calls.some((call) => call.includes("/takeover-requests/tak-1/restore"))).toBe(true);
  });

});
