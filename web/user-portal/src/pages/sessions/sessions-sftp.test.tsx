import { render, screen, waitFor, within, fireEvent } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { Api } from "../../shared/api";
import { ScreenWorkspaceProvider } from "../../app/ScreenWorkspace";
import { Sessions } from "./Sessions";

const requester = "user-1";
const expiresAt = new Date(Date.now() + 60_000).toISOString();
const session = { id: "session-1", status: "active", protocol: "ssh", requestedBy: requester, privilegedAccountId: "account-1", justification: "maintenance", breakGlass: false, approvalRequired: false, expiresAt };

function renderSessions(enabled: boolean, protocol = "ssh") {
  const openSFTP = vi.fn();
  const api = new Api(async (path) => {
    if (path.startsWith("/me/sessions")) return new Response(JSON.stringify({ sessions: [{ ...session, protocol }], next: "" }), { status: 200 });
    return new Response("not found", { status: 404 });
  });
  api.setToken("in-memory-test-token");
  const view = render(
    <ScreenWorkspaceProvider api={api}>
      <Sessions api={api} requester={requester} accountNames={new Map([["account-1", "Target SSH"]])} onSignOut={vi.fn()} onOpenTerminal={vi.fn()} terminalEnabled={false} onOpenSFTP={openSFTP} sftpEnabled={enabled} onOpenWorkbench={vi.fn()} onOpenDetail={vi.fn()} />
    </ScreenWorkspaceProvider>,
  );
  return { ...view, openSFTP };
}

describe("ADR-0202 User Portal entry point", () => {
  it("offers the explorer only when the deployment flag is enabled and the session is SSH", async () => {
    const disabled = renderSessions(false);
    await screen.findByRole("heading", { name: "Mes sessions" });
    await waitFor(() => expect(screen.getByText("session-1")).toBeTruthy());
    expect(screen.queryByRole("button", { name: "Parcourir les fichiers" })).toBeNull();
    disabled.unmount();

    const enabled = renderSessions(true);
    await screen.findByRole("heading", { name: "Mes sessions" });
    const row = await screen.findByText("session-1").then((node) => node.closest("tr")!);
    const button = within(row).getByRole("button", { name: "Parcourir les fichiers" });
    fireEvent.click(button);
    expect(enabled.openSFTP).toHaveBeenCalledOnce();
    expect(enabled.openSFTP).toHaveBeenCalledWith("session-1");
    enabled.unmount();

    renderSessions(true, "rdp");
    await screen.findByRole("heading", { name: "Mes sessions" });
    await waitFor(() => expect(screen.getByText("session-1")).toBeTruthy());
    expect(screen.queryByRole("button", { name: "Parcourir les fichiers" })).toBeNull();
  });
});
