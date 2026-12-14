import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { ReactNode } from "react";
import { Api } from "../../shared/api";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { Sessions } from "./Sessions";

const pending = { items: [], page: 1, pageSize: 50, totalItems: 0 };
const active = {
  id: "sess_active_1", status: "active", protocol: "ssh", requestedBy: "alice",
  privilegedAccountId: "acc_prod", justification: "maintenance window", breakGlass: true,
  createdAt: "2026-12-13T10:00:00Z", expiresAt: "2026-12-13T11:00:00Z", ticket: "CHG-42",
};

function renderSessions(api: Api, accountsList: boolean) {
  const node: ReactNode = (
    <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { "accounts.list": accountsList })}>
      <SignedInContext.Provider value={{ api, who: null, signOut: () => undefined }}>
        <Sessions />
      </SignedInContext.Provider>
    </CapabilitiesContext.Provider>
  );
  return render(node);
}

describe("Active sessions in the live workspace (ADR-0198)", () => {
  it("uses audited active search, resolves account names only with accounts.list, and pages by cursor", async () => {
    const { api, calls } = fakeApi({
      "GET /sessions": { body: pending },
      "GET /sessions/search": { body: { sessions: [active], next: "next-active" } },
      "GET /vault/accounts": { body: { items: [{ id: "acc_prod", name: "Production database" }], page: 1, pageSize: 100, totalItems: 1 } },
    });
    renderSessions(api, true);

    expect(await screen.findByText("Production database")).toBeTruthy();
    expect(screen.getByText("CHG-42")).toBeTruthy();
    expect(screen.getByText("Oui")).toBeTruthy();
    const first = calls.find((call) => call.path.startsWith("/sessions/search?"));
    expect(first?.method).toBe("GET");
    const params = new URL(first!.path, "http://localhost").searchParams;
    expect(params.get("status")).toBe("active");
    expect(params.get("from")).toBeTruthy();
    expect(params.get("to")).toBeTruthy();
    expect(calls.some((call) => call.path === "/vault/accounts?page=1&pageSize=100")).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: "Page suivante" }));
    await waitFor(() => {
      const requests = calls.filter((call) => call.path.startsWith("/sessions/search?"));
      expect(new URL(requests[requests.length - 1].path, "http://localhost").searchParams.get("cursor")).toBe("next-active");
    });
  });

  it("falls back to the account identifier without accounts.list", async () => {
    const { api, calls } = fakeApi({
      "GET /sessions": { body: pending },
      "GET /sessions/search": { body: { sessions: [active], next: "" } },
    });
    renderSessions(api, false);
    expect(await screen.findByText("acc_prod")).toBeTruthy();
    expect(calls.some((call) => call.path.startsWith("/vault/accounts"))).toBe(false);
  });

  it("fails closed and removes rows when the audited search is unavailable", async () => {
    const { api } = fakeApi({
      "GET /sessions": { body: pending },
      "GET /sessions/search": { status: 503, body: "unavailable" },
    });
    renderSessions(api, false);
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("sess_active_1")).toBeNull();
  });


  it("filters by text and protocol, and clears filters back to the default window", async () => {
    const { api, calls } = fakeApi({
      "GET /sessions": { body: pending },
      "GET /sessions/search": { body: { sessions: [], next: "" } },
    });
    renderSessions(api, false);
    expect(await screen.findByText("Aucune session active que vous puissiez consulter.")).toBeTruthy();

    fireEvent.change(screen.getByLabelText("Recherche"), { target: { value: "production" } });
    fireEvent.change(screen.getByLabelText("Protocole"), { target: { value: "rdp" } });
    fireEvent.click(screen.getByRole("button", { name: "Rechercher" }));
    expect(await screen.findByText("Aucune session ne correspond à ces filtres.")).toBeTruthy();
    const filtered = calls.filter((call) => call.path.startsWith("/sessions/search?"));
    const params = new URL(filtered[1].path, "http://localhost").searchParams;
    expect(params.get("q")).toBe("production");
    expect(params.get("protocol")).toBe("rdp");

    fireEvent.click(screen.getByRole("button", { name: "Effacer les filtres" }));
    await waitFor(() => {
      const requests = calls.filter((call) => call.path.startsWith("/sessions/search?"));
      const cleared = new URL(requests[2].path, "http://localhost").searchParams;
      expect(cleared.has("q")).toBe(false);
      expect(cleared.has("protocol")).toBe(false);
    });
    expect((screen.getByLabelText("Recherche") as HTMLInputElement).value).toBe("");
  });

  it("rejects a query shorter than three characters without another audited read", async () => {
    const { api, calls } = fakeApi({
      "GET /sessions": { body: pending },
      "GET /sessions/search": { body: { sessions: [], next: "" } },
    });
    renderSessions(api, false);
    await screen.findByText("Aucune session active que vous puissiez consulter.");
    const before = calls.filter((call) => call.path.startsWith("/sessions/search?")).length;
    fireEvent.change(screen.getByLabelText("Recherche"), { target: { value: "db" } });
    fireEvent.click(screen.getByRole("button", { name: "Rechercher" }));
    expect((await screen.findByRole("alert")).textContent).toContain("au moins 3 caractères");
    expect(calls.filter((call) => call.path.startsWith("/sessions/search?")).length).toBe(before);
  });
});
