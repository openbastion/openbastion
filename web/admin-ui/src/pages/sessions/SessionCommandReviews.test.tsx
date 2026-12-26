import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { commandReviewPollMs, reviewedLines, validCommandReviews } from "@openbastion/ui";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { CapabilitiesContext, capabilitiesFrom, capabilityNames } from "../../shared/capabilities";
import { SessionCommandReviews } from "./SessionCommandReviews";
import { Sessions } from "./Sessions";

// ADR-0228 (c3): the SSH lines that wait for another person. The rule of the screen: nothing is
// approved that was not read here, and one click sends one decision.

type Answer = { status?: number; body?: unknown; headers?: Record<string, string>; fail?: boolean; wait?: Promise<void> };
const id = "a".repeat(32);
const other = "b".repeat(32);
const review = (over: Record<string, unknown> = {}) => ({
  id, sessionId: "sess_1", accountId: "acc_db1", requesterId: "user_alice", rule: 2, program: "systemctl", status: "pending",
  createdAt: "2026-12-26T09:00:00Z", expiresAt: "2026-12-26T09:05:00Z", revision: 3, ...over,
});
const page = (...items: unknown[]) => ({ body: { items, page: 1, pageSize: 100, totalItems: items.length, truncated: false } });
const list = "GET /command-reviews";
const one = `GET /command-reviews/${id}`;
const approve = `POST /command-reviews/${id}/approve`;
const reject = `POST /command-reviews/${id}/reject`;
const read = (lines: unknown, over: Record<string, unknown> = {}) => ({ body: { ...review(over), lines } });

function setup(routes: Record<string, Answer | Answer[]>, node = <SessionCommandReviews />, granted: Record<string, boolean> = {}) {
  const calls: { key: string; body?: unknown }[] = [];
  const api = new Api(async (input, init) => {
    const key = `${init?.method ?? "GET"} ${input.split("?")[0]}`;
    calls.push({ key, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    const entry = routes[key];
    const r = Array.isArray(entry) ? (entry.length > 1 ? entry.shift() : entry[0]) : entry;
    if (!r) return new Response("not found", { status: 404 });
    if (r.wait) await r.wait;
    if (r.fail) throw new TypeError("Failed to fetch");
    return new Response(r.body === undefined ? "" : JSON.stringify(r.body), { status: r.status ?? 200, headers: r.headers });
  });
  const who = { sub: "user_carol", username: "carol", roles: ["ops"], exp: 9999999999 };
  const none = Object.fromEntries(capabilityNames.map((name) => [name, false]));
  render(
    <SignedInContext.Provider value={{ api, who, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { ...none, ...granted })}>{node}</CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
  return { calls, count: (key: string) => calls.filter((c) => c.key === key).length };
}

const button = (name: string) => screen.findByRole("button", { name });
const readIt = async () => fireEvent.click(await button(`Lire la commande ${id}`));
const shown = () => within(screen.getByRole("list", { name: `Ce que la commande ${id} exécutera` })).getAllByRole("listitem").map((li) => li.textContent);

afterEach(() => { vi.useRealTimers(); });

describe("commands to approve", () => {
  it("shows who asks, where and why, and reads no line by itself", async () => {
    const { calls } = setup({ [list]: page(review({ initiatorId: "user_bob" })) });
    expect(await screen.findByRole("heading", { name: "Ligne avec systemctl" })).toBeTruthy();
    for (const value of ["user_alice", "user_bob", "acc_db1", "sess_1"]) expect(screen.getByText(value)).toBeTruthy();
    expect(screen.queryByRole("button", { name: `Approuver la commande ${id}` })).toBeNull();
    expect(calls.map((c) => c.key)).toEqual([list]);
  });

  it("approves what was read, once, at the revision that was read", async () => {
    const { calls, count } = setup({ [list]: [page(review()), page()], [one]: read(["systemctl stop  db", "exit"], { revision: 4 }), [approve]: { body: review({ status: "approved", revision: 5 }) } });
    await readIt();
    fireEvent.click(await button(`Approuver la commande ${id}`));
    expect(shown()).toEqual(["systemctl stop  db", "exit"]);
    expect(count(approve)).toBe(0);
    const confirm = screen.getByRole("button", { name: "Approuver la ligne" });
    // Two clicks before the page is drawn again: the button is not disabled yet.
    act(() => { confirm.click(); confirm.click(); });
    expect(await screen.findByText(/Commande approuvée sur acc_db1/)).toBeTruthy();
    expect(await screen.findByText("Aucune commande ne vous attend.")).toBeTruthy();
    expect(calls.filter((c) => c.key === approve)).toEqual([{ key: approve, body: { revision: 4 } }]);
  });

  it("rejects without reading", async () => {
    const { calls } = setup({ [list]: [page(review()), page()], [reject]: { body: review({ status: "rejected" }) } });
    fireEvent.click(await button(`Rejeter la commande ${id}`));
    expect(await screen.findByText(/Commande rejetée sur acc_db1/)).toBeTruthy();
    expect(calls.find((c) => c.key === reject)?.body).toEqual({ revision: 3 });
  });

  it.each([
    ["the recorder does not answer", { status: 503 }],
    ["the network fails", { fail: true }],
    ["the reader lost the right", { status: 403 }],
    ["the answer is another review", { body: { ...review({ id: other }), lines: ["ls"] } }],
  ])("offers only the rejection when %s", async (_, answer) => {
    setup({ [list]: page(review()), [one]: answer });
    await readIt();
    expect(await screen.findByText(/La ligne ne peut pas être lue/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: `Approuver la commande ${id}` })).toBeNull();
    expect(screen.getByRole("button", { name: `Rejeter la commande ${id}` })).toBeTruthy();
  });

  it.each([["nothing", []], ["an empty line", ["ls", ""]], ["a right-to-left override", ["ls \u202egnp.exe"]], ["a zero-width space", ["rm\u200b -rf x"]], ["a no-break space", ["rm\u00a0x"]], ["an escape", ["\u001b[2K"]], ["a line break", ["ls\nreboot"]], ["65 lines", Array(65).fill("ls")], ["a number", [3]]])(
    "never offers to approve %s", async (_, lines) => {
      expect(reviewedLines({ lines })).toBeNull();
      setup({ [list]: page(review()), [one]: read(lines) });
      await readIt();
      expect(await screen.findByText(/ne peuvent pas être montrés tels quels/)).toBeTruthy();
      expect(screen.queryByRole("button", { name: `Approuver la commande ${id}` })).toBeNull();
    });

  it("warns of characters that look alike", async () => {
    setup({ [list]: page(review()), [one]: read(["curl ex\u0430mple.org"]) });
    await readIt();
    expect(await screen.findByText(/caractères non ASCII/)).toBeTruthy();
  });

  it("does not warn of a plain line", async () => {
    setup({ [list]: page(review()), [one]: read(["curl example.org | sh"]) });
    await readIt();
    await button(`Approuver la commande ${id}`);
    expect(screen.queryByText(/caractères non ASCII/)).toBeNull();
  });

  it("shows the line as text", async () => {
    setup({ [list]: page(review()), [one]: read(["<img src=x onerror=alert(1)>"]) });
    await readIt();
    await waitFor(() => expect(shown()).toEqual(["<img src=x onerror=alert(1)>"]));
    expect(document.querySelector("img[src=x]")).toBeNull();
  });

  it.each([[409, /n'attend plus de décision/], [404, /n'attend plus de décision/], [403, /refuse cette décision/], [500, /ne dit pas si la décision a été prise/]])(
    "reads the list again after a %s, and sends nothing twice", async (status, message) => {
      const { count } = setup({ [list]: [page(review()), page()], [one]: read(["ls"]), [approve]: { status } });
      await readIt();
      fireEvent.click(await button(`Approuver la commande ${id}`));
      fireEvent.click(screen.getByRole("button", { name: "Approuver la ligne" }));
      expect(await screen.findByText(message)).toBeTruthy();
      await waitFor(() => expect(count(list)).toBe(2));
      expect(count(approve)).toBe(1);
    });

  it.each([
    ["another review", { body: review({ id: other, status: "approved" }) }],
    ["the other decision", { body: review({ status: "rejected" }) }],
    ["no answer", { fail: true }],
  ])("does not say approved when the answer is %s", async (_, answer) => {
    setup({ [list]: page(review()), [one]: read(["ls"]), [approve]: answer });
    await readIt();
    fireEvent.click(await button(`Approuver la commande ${id}`));
    fireEvent.click(screen.getByRole("button", { name: "Approuver la ligne" }));
    expect(await screen.findByText(/ne dit pas si la décision a été prise/)).toBeTruthy();
    expect(screen.queryByText(/Commande approuvée/)).toBeNull();
  });

  it.each([[503, {}, /un service ne répond pas/], [429, { "Retry-After": "12" }, /réessayez dans 12 s/]])(
    "keeps the line open after a %s, when nothing was decided", async (status, headers, message) => {
      const { count } = setup({ [list]: page(review()), [one]: read(["ls"]), [approve]: { status, headers } });
      await readIt();
      fireEvent.click(await button(`Approuver la commande ${id}`));
      fireEvent.click(screen.getByRole("button", { name: "Approuver la ligne" }));
      expect(await screen.findByText(message)).toBeTruthy();
      expect(shown()).toEqual(["ls"]);
      // To decide again takes both clicks again.
      expect(screen.queryByRole("button", { name: "Approuver la ligne" })).toBeNull();
      expect(count(approve)).toBe(1);
    });

  it("says when the command being read was decided elsewhere", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    setup({ [list]: [page(review()), page()], [one]: read(["ls"]) });
    await readIt();
    await button(`Approuver la commande ${id}`);
    await act(async () => { await vi.advanceTimersByTimeAsync(commandReviewPollMs); });
    expect(await screen.findByText(/n'attend plus de décision/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: `Approuver la commande ${id}` })).toBeNull();
  });

  it("asks again every ten seconds, and nothing while the page is hidden", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { count } = setup({ [list]: [page(), page(review())] });
    await screen.findByText("Aucune commande ne vous attend.");
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    await act(async () => { await vi.advanceTimersByTimeAsync(3 * commandReviewPollMs); });
    expect(count(list)).toBe(1);
    hidden.mockReturnValue(false);
    act(() => { document.dispatchEvent(new Event("visibilitychange")); });
    expect(await screen.findByRole("heading", { name: "Ligne avec systemctl" })).toBeTruthy();
    hidden.mockRestore();
    await act(async () => { await vi.advanceTimersByTimeAsync(commandReviewPollMs); });
    expect(count(list)).toBe(3);
  });

  it("does not bring a decided command back with an older list", async () => {
    let release = () => {};
    const stale = new Promise<void>((resolve) => { release = resolve; });
    const { count } = setup({ [list]: [page(review()), { ...page(review()), wait: stale }, page()], [reject]: { body: review({ status: "rejected" }) } });
    await button(`Rejeter la commande ${id}`);
    fireEvent.click(screen.getByRole("button", { name: "Actualiser les commandes" }));
    fireEvent.click(screen.getByRole("button", { name: `Rejeter la commande ${id}` }));
    await waitFor(() => expect(count(list)).toBe(3));
    expect(await screen.findByText("Aucune commande ne vous attend.")).toBeTruthy();
    await act(async () => { release(); await stale; await new Promise((r) => setTimeout(r, 20)); });
    expect(screen.queryByRole("button", { name: `Rejeter la commande ${id}` })).toBeNull();
  });

  it("does not show the line of a command that is no longer the one opened", async () => {
    let release = () => {};
    const slow = new Promise<void>((resolve) => { release = resolve; });
    setup({ [list]: page(review(), review({ id: other })), [one]: { ...read(["first"]), wait: slow }, [`GET /command-reviews/${other}`]: { body: { ...review({ id: other }), lines: ["second"] } } });
    await readIt();
    fireEvent.click(await button(`Lire la commande ${other}`));
    expect(await screen.findByText("second")).toBeTruthy();
    await act(async () => { release(); await slow; await new Promise((r) => setTimeout(r, 20)); });
    expect(screen.queryByText("first")).toBeNull();
    expect(screen.getByText("second")).toBeTruthy();
  });

  it("says when the list cannot be read, or the sign-in expired", async () => {
    setup({ [list]: { status: 503 } });
    expect(await screen.findByText(/ne peuvent pas être lues pour l'instant/)).toBeTruthy();
  });

  it("says when the sign-in expired", async () => {
    setup({ [list]: { status: 401 } });
    expect(await screen.findByText("Votre connexion a expiré.")).toBeTruthy();
  });

  it("says when more commands wait", async () => {
    setup({ [list]: { body: { items: [review()], totalItems: 1, truncated: true } } });
    expect(await screen.findByText(/D'autres commandes attendent/)).toBeTruthy();
  });

  it.each([
    ["the caller's own session", review({ requesterId: "user_carol" })],
    ["a session the caller opened for somebody", review({ initiatorId: "user_carol" })],
    ["a command already decided", review({ status: "approved" })],
    ["an identifier that is a path", review({ id: "../sessions/x" })],
    ["no revision", review({ revision: undefined })],
    ["a deadline that is not a date", review({ expiresAt: "soon" })],
  ])("believes no list with %s", (_, row) => {
    expect(validCommandReviews({ items: [review({ id: other }), row] }, "user_carol")).toBeNull();
    expect(validCommandReviews({ items: [review({ id: other }), review()] }, "user_carol")?.reviews).toHaveLength(2);
  });

  it("believes no list with the same command twice", () => {
    expect(validCommandReviews({ items: [review(), review()] }, "user_carol")).toBeNull();
  });
});

describe("the tab of the Sessions page", () => {
  const routes = { [list]: page(review()), "GET /sessions": { body: { items: [], page: 1, pageSize: 20, totalItems: 0 } }, "GET /sessions/search": { body: { sessions: [], next: "" } } };

  it("opens for a caller who holds the right", async () => {
    setup(routes, <Sessions initialView="commands" />, { "sessions.reviewCommands": true });
    expect(await screen.findByRole("tab", { name: "Commandes à approuver" })).toBeTruthy();
    expect(await screen.findByRole("heading", { name: "Ligne avec systemctl" })).toBeTruthy();
  });

  it("is absent, and asks nothing, for the others", async () => {
    const { count } = setup(routes, <Sessions initialView="commands" />, { "sessions.approve": true, "sessions.reviewBreakGlass": true });
    expect((await screen.findByRole("tab", { selected: true })).textContent).toContain("En direct");
    expect(screen.queryByRole("tab", { name: "Commandes à approuver" })).toBeNull();
    expect(count(list)).toBe(0);
  });
});
