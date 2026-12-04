import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { MySessions } from "./MySessions";

// GET /me/sessions (ADR-0161): the caller's own sessions, page by page, nothing shown of a page the
// server could not vouch for.

const session = (id: string, status: string) => ({
  id, status, protocol: "ssh", requestedBy: "u_alice", privilegedAccountId: "acc_db", justification: "patch", breakGlass: false, expiresAt: "2030-01-01T00:00:00Z",
});

function mount(routes: Record<string, { status?: number; body?: unknown }>) {
  const { api, calls } = fakeApi(routes);
  const onOpen = vi.fn();
  render(<SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}><MySessions onOpen={onOpen} /></SignedInContext.Provider>);
  return { calls, onOpen };
}

describe("MySessions (ADR-0161)", () => {
  it("lists the caller's sessions, opens one, and asks for the next page with the cursor given", async () => {
    const { calls, onOpen } = mount({
      "GET /me/sessions?limit=50": { body: { sessions: [session("s2", "active"), session("s1", "denied")], next: "CUR" } },
      "GET /me/sessions?limit=50&before=CUR": { body: { sessions: [session("s0", "expired")], next: "" } },
    });
    expect(await screen.findByText("s2")).toBeTruthy();
    expect(screen.getByRole("cell", { name: "Refusée" })).toBeTruthy();
    fireEvent.click(screen.getAllByRole("button", { name: "Ouvrir" })[0]);
    expect(onOpen).toHaveBeenCalledWith("s2");
    fireEvent.click(screen.getByRole("button", { name: "Sessions plus anciennes" }));
    expect(await screen.findByText("s0")).toBeTruthy();
    expect(screen.getByText("s2")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Sessions plus anciennes" })).toBeNull();
    expect(calls.map((c) => c.path)).toEqual(["/me/sessions?limit=50", "/me/sessions?limit=50&before=CUR"]);
    expect(calls.every((c) => !c.path.includes("callerId") && !c.path.includes("requestedBy"))).toBe(true);
  });

  it("filters on the status, and says when nothing has it", async () => {
    const { calls } = mount({
      "GET /me/sessions?limit=50": { body: { sessions: [session("s2", "active")], next: "" } },
      "GET /me/sessions?limit=50&status=denied": { body: { sessions: [], next: "" } },
    });
    await screen.findByText("s2");
    fireEvent.change(screen.getByLabelText("Statut"), { target: { value: "denied" } });
    expect(await screen.findByText("Aucune de vos sessions n'a ce statut.")).toBeTruthy();
    expect(calls[calls.length - 1].path).toBe("/me/sessions?limit=50&status=denied");
  });

  it("shows no list of a page the server could not vouch for, nor of an answer that is not a page", async () => {
    mount({ "GET /me/sessions?limit=50": { status: 503, body: "Service Unavailable" } });
    expect((await screen.findByRole("alert")).textContent).toMatch(/Aucune liste partielle/);
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("refuses an answer that is not a page of sessions", async () => {
    mount({ "GET /me/sessions?limit=50": { body: { sessions: [{ id: "s1" }] } } });
    expect((await screen.findByRole("alert")).textContent).toMatch(/Impossible de charger vos sessions/);
    await waitFor(() => expect(screen.queryByText("s1")).toBeNull());
  });

  it("drops what it showed when a later page cannot be vouched for: no partial list", async () => {
    mount({
      "GET /me/sessions?limit=50": { body: { sessions: [session("s2", "active")], next: "CUR" } },
      "GET /me/sessions?limit=50&before=CUR": { status: 503, body: "Service Unavailable" },
    });
    await screen.findByText("s2");
    fireEvent.click(screen.getByRole("button", { name: "Sessions plus anciennes" }));
    expect((await screen.findByRole("alert")).textContent).toMatch(/Aucune liste partielle/);
    expect(screen.queryByText("s2")).toBeNull();
    expect(screen.queryByRole("table")).toBeNull();
  });
});
