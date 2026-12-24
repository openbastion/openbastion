import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { App } from "./App";
import { fakeApi, fakeToken } from "../test-helpers";
import { destinations, tabFromPath, tabPath } from "./navigation";

// ADR-0137: the destination is the address, with explicit 403/404 and a return to the requested
// address after the sign-in.
async function signIn(entry: string, roles: string[], routes: Parameters<typeof fakeApi>[0] = {}, rightsAfter: Promise<void> = Promise.resolve()) {
  const token = fakeToken("alice", roles);
  const { api } = fakeApi({
    "POST /auth/login": { body: { accessToken: token, expiresIn: 3600 } },
    ...routes,
  });
  const request = api.request.bind(api);
  vi.spyOn(api, "request").mockImplementation(async (...args: Parameters<typeof api.request>) => {
    if (args[1] === "/auth/me/capabilities") await rightsAfter;
    return request(...args);
  });
  render(<App api={api} initialEntries={[entry]} location={{ pathname: "/ui/", search: "" } as Location} navigate={vi.fn()} />);
  fireEvent.change(await screen.findByLabelText("Utilisateur"), { target: { value: "alice" } });
  fireEvent.click(screen.getByText("Continuer"));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByText("Se connecter"));
}

describe("ADR-0137 — navigation adressable", () => {
  it("derives every path from the single declaration", () => {
    expect(new Set(destinations.map((d) => d.path)).size).toBe(destinations.length);
    for (const d of destinations) expect(tabFromPath(tabPath(d.id))).toBe(d.id);
    expect(tabFromPath("/nope")).toBeUndefined();
  });

  it("returns to the requested address after the sign-in", async () => {
    window.localStorage.clear();
    await signIn("/sessions", ["platform-admin"]);
    await screen.findByRole("button", { name: /alice.*platform-admin/ });
    const navigation = screen.getByRole("navigation", { name: "Sections" });
    expect(within(navigation).getByRole("button", { name: "Sessions" }).getAttribute("aria-current")).toBe("page");
  });

  it("answers an unknown address with an explicit 404 and no current destination", async () => {
    window.localStorage.clear();
    await signIn("/nope", ["platform-admin"]);
    expect(await screen.findByText("Page introuvable")).toBeTruthy();
    await waitFor(() => expect(document.querySelector('[aria-current="page"]')).toBeNull());
  });

  it("redirects a destination with tabs to its first tab and follows a tab address", async () => {
    window.localStorage.clear();
    await signIn("/access", ["platform-admin"]);
    expect(await screen.findByRole("tab", { name: /Ressources/ })).toBeTruthy();
    expect(screen.getByRole("tab", { name: /Ressources/ }).getAttribute("aria-selected")).toBe("true");
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }));
    await waitFor(() => expect(screen.getByRole("tab", { name: /Comptes/ }).getAttribute("aria-selected")).toBe("true"));
  });

  it("opens a destination on the first tab the caller has something in, not on a refused one", async () => {
    window.localStorage.clear();
    let answer = () => {};
    const rightsAfter = new Promise<void>((resolve) => { answer = resolve; });
    await signIn("/access", ["helpdesk"], {
      "GET /auth/me/capabilities": { body: { capabilities: { "users.read": true } } },
      "GET /directory/users/search": { body: { items: [], page: 1, pageSize: 50, totalItems: 0 } },
    }, rightsAfter);
    await screen.findByRole("button", { name: /alice.*helpdesk/ });
    // Time for the page's own chunk to load, had a tab been chosen before the rights are known.
    await import("../pages/accounts/Accounts");
    await new Promise((resolve) => setTimeout(resolve, 200));
    expect(screen.queryByRole("tab")).toBeNull();
    answer();
    expect((await screen.findByRole("tab", { name: "Utilisateurs" })).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByText("Accès refusé")).toBeNull();
  });

  it("opens the tab named by the address, and answers an unknown tab with a 404", async () => {
    window.localStorage.clear();
    await signIn("/audit/evidence", ["platform-admin"]);
    await waitFor(() => expect(screen.getByRole("tab", { name: /Preuves/ }).getAttribute("aria-selected")).toBe("true"));
  });

  it("answers an unknown tab with a 404", async () => {
    window.localStorage.clear();
    await signIn("/sessions/nope", ["platform-admin"]);
    expect(await screen.findByText("Page introuvable")).toBeTruthy();
  });
});

describe("ADR-0198 — inspection adressable", () => {
  it("opens from ?inspect=, closes, and reopens from the active-session row", async () => {
    window.localStorage.clear();
    const session = {
      id: "sess_query", status: "active", protocol: "ssh", requestedBy: "alice",
      privilegedAccountId: "acc_prod", justification: "maintenance window", breakGlass: false,
      createdAt: "2026-12-13T10:00:00Z", expiresAt: "2026-12-13T11:00:00Z",
    };
    const { api, calls } = fakeApi({
      "POST /auth/login": { body: { accessToken: fakeToken("alice", ["platform-admin"]), expiresIn: 3600 } },
      "GET /auth/me/capabilities": { body: { capabilities: { "recordings.read": false } } },
      "GET /sessions?status=pending_approval": { body: { items: [], page: 1, pageSize: 50, totalItems: 0 } },
      "GET /sessions/search": { body: { sessions: [session], next: "" } },
      "GET /sessions/sess_query": { body: session },
    });
    render(<App api={api} initialEntries={["/sessions/live?inspect=sess_query"]} location={{ pathname: "/ui/", search: "" } as Location} navigate={vi.fn()} />);
    fireEvent.change(await screen.findByLabelText("Utilisateur"), { target: { value: "alice" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
    fireEvent.click(screen.getByText("Se connecter"));

    expect(await screen.findByText("maintenance window")).toBeTruthy();
    await waitFor(() => expect(calls.filter((call) => call.path === "/sessions/sess_query")).toHaveLength(1));
    fireEvent.click(screen.getByRole("button", { name: "Fermer l'inspection" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Inspection de session" })).toBeNull());

    const inspectButton = await screen.findByRole("button", { name: "Inspecter la session sess_query" });
    // Its own column, last, named for assistive technology; the requester's cell keeps its two lines.
    const row = inspectButton.closest("tr") as HTMLTableRowElement;
    expect(row.lastElementChild?.contains(inspectButton)).toBe(true);
    expect(row.firstElementChild?.querySelector("button")).toBeNull();
    const headers = within(row.closest("table") as HTMLTableElement).getAllByRole("columnheader").map((th) => th.textContent);
    expect(headers.at(-1)).toBe("Inspection");
    expect(headers).toHaveLength(row.children.length);
    // § 11: `q` matches stored values, never a person's name.
    expect(screen.getByRole("searchbox", { name: "Recherche" }).getAttribute("placeholder")).toBe("Identifiant, justification ou ticket…");
    fireEvent.click(inspectButton);
    expect(await screen.findByText("maintenance window")).toBeTruthy();
    await waitFor(() => expect(calls.filter((call) => call.path === "/sessions/sess_query")).toHaveLength(2));
    fireEvent.click(screen.getByRole("button", { name: "Fermer l'inspection" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Inspection de session" })).toBeNull());
    expect(document.activeElement).toBe(inspectButton);
  });
});
