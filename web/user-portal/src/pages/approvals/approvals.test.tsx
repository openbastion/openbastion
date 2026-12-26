import { describe, expect, it } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { App } from "../../app/App";
import { validApprovals } from "./approvals";

// UP-06, approvals (ADR-0075): the requests the caller can decide (GET /sessions?status=
// pending_approval), and a decision on each (POST /sessions/{id}/approve or /reject) after a
// confirmation that names it. A page outside the contract is rejected whole, the caller's own
// request included; one request per click, never replayed; an answer that does not say what
// happened reads the list again.

type Answer = { status?: number; body?: unknown; headers?: Record<string, string>; fail?: boolean; hang?: boolean };
type Call = { method: string; path: string; body?: unknown; auth?: string; signal?: AbortSignal };

function fakeApi(routes: Record<string, Answer | Answer[]>) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    const headers = (init?.headers ?? {}) as Record<string, string>;
    calls.push({ method, path: input, body: init?.body, auth: headers["Authorization"], signal: init?.signal ?? undefined });
    const entry = routes[`${method} ${input}`] ?? routes[`${method} ${input.split("?")[0]}`];
    const r = Array.isArray(entry) ? (entry.length > 1 ? entry.shift() : entry[0]) : entry;
    if (!r) return new Response("not found", { status: 404 });
    if (r.fail) throw new TypeError("Failed to fetch");
    if (r.hang) return new Promise<Response>((_, reject) => init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))));
    return new Response(r.body === undefined ? "" : typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200, headers: r.headers });
  });
  return { api, calls };
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const me = "u_manager";
const token = `${enc({ alg: "HS256" })}.${enc({ sub: me, username: "manager", roles: ["dba-lead"], exp: 9999999999 })}.sig`;
const soon = new Date(Date.now() + 900_000).toISOString().replace(/\.\d+Z$/, "Z");

const request = (id: string, over: Record<string, unknown> = {}) => ({
  id, status: "pending_approval", protocol: "ssh", requestedBy: "u_alice", privilegedAccountId: "acc_db1",
  justification: `besoin ${id}`, breakGlass: false, approvalRequired: true, ticket: `CHG-${id}`, expiresAt: soon, ...over,
});
const page = (items: unknown[], extra: Record<string, unknown> = {}) => ({ body: { items, page: 1, pageSize: 100, totalItems: items.length, ...extra } });

async function openApprovals(routes: Record<string, Answer | Answer[]>) {
  const fake = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } }, "GET /command-reviews": page([]), ...routes });
  const view = render(<App api={fake.api} />);
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "manager" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  await screen.findByRole("heading", { name: "Mon espace" });
  fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Approbations"));
  await screen.findByRole("heading", { name: "Demandes à décider" });
  return { ...fake, view };
}

const items = () => screen.queryByRole("list", { name: "Demandes à décider" }) ? within(screen.getByRole("list", { name: "Demandes à décider" })).getAllByRole("listitem") : [];
const reads = (calls: Call[]) => calls.filter((c) => c.method === "GET" && c.path.startsWith("/sessions?"));
const decisions = (calls: Call[]) => calls.filter((c) => c.method === "POST" && c.path.startsWith("/sessions/"));

describe("User Portal — UP-06, approvals", () => {
  it("lists what the caller may decide, with what a decision needs", async () => {
    const { calls } = await openApprovals({ "GET /sessions": page([request("s1"), request("s2", { breakGlass: true, approvalRequired: false, ticket: undefined, protocol: "ssh" })]) });
    await waitFor(() => expect(items()).toHaveLength(2));
    const [first, second] = items();
    expect(within(first).getByRole("heading").textContent).toMatch(/Demande sur acc_db1.*Approbation/);
    expect(within(first).getByText("u_alice")).toBeTruthy();
    expect(within(first).getByText("besoin s1")).toBeTruthy();
    expect(within(first).getByText("CHG-s1")).toBeTruthy();
    expect(first.querySelector("time")?.getAttribute("dateTime")).toBe(soon);
    expect(within(second).getByText("Urgence")).toBeTruthy();
    expect(reads(calls).map((c) => [c.path, c.auth])).toEqual([["/sessions?status=pending_approval&page=1&pageSize=100", `Bearer ${token}`]]);
  });

  it("names both people of a session an administrator asked for somebody else", async () => {
    await openApprovals({ "GET /sessions": page([request("s1", { requestedBy: "u_admin", onBehalfOf: "u_alice" }), request("s2")]) });
    await waitFor(() => expect(items()).toHaveLength(2));
    expect(within(items()[0]).getByText("Session destinée à").nextElementSibling?.textContent).toBe("u_alice");
    expect(within(items()[0]).getByText("Demandeur").nextElementSibling?.textContent).toBe("u_admin");
    expect(within(items()[1]).queryByText("Session destinée à")).toBeNull();
    fireEvent.click(within(items()[0]).getByRole("button", { name: "Approuver la demande s1" }));
    expect(within(items()[0]).getByText(/devient active pour u_alice/)).toBeTruthy();
    fireEvent.click(within(items()[1]).getByRole("button", { name: "Approuver la demande s2" }));
    expect(within(items()[1]).getByText(/devient active pour le demandeur/)).toBeTruthy();
  });

  it("says when nothing waits — the same answer for whoever has no authority", async () => {
    await openApprovals({ "GET /sessions": page([]) });
    expect(await screen.findByText("Aucune demande ne vous attend.")).toBeTruthy();
  });

  it("says when the list was cut at 100", async () => {
    await openApprovals({ "GET /sessions": page([request("s1")], { truncated: true }) });
    expect(await screen.findByText(/plus de 100 demandes en attente/)).toBeTruthy();
    expect(items()).toHaveLength(1);
  });

  it("renders every value as text", async () => {
    const { view } = await openApprovals({ "GET /sessions": page([request("s1", { justification: "<img src=x onerror=alert(1)>", requestedBy: "<b>bob</b>" })]) });
    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(view.container.querySelector("img, b")).toBeNull();
  });

  it.each([
    ["a request that is not pending", [request("s1", { status: "active" })]],
    ["the caller's own request", [request("s1", { requestedBy: me })]],
    ["a request an administrator made for the caller", [request("s1", { requestedBy: "u_admin", onBehalfOf: me })]],
    ["a beneficiary that is not a name", [request("s1", { onBehalfOf: 42 })]],
    ["a request without a requester", [request("s1", { requestedBy: "" })]],
    ["the same request twice", [request("s1"), request("s1")]],
    ["a row outside the contract", [request("s1", { expiresAt: "soon" })]],
    ["more requests than asked", Array.from({ length: 101 }, (_, i) => request(`s${i}`))],
  ])("rejects whole a page with %s", async (_why, rows) => {
    expect(validApprovals(page(rows).body, me)).toBeNull();
    await openApprovals({ "GET /sessions": page(rows) });
    expect((await screen.findByRole("alert")).textContent).toBe("Les demandes à décider ne peuvent pas être lues pour l'instant. Réessayez plus tard.");
    expect(items()).toHaveLength(0);
  });

  it.each([
    ["a truncated flag that is not a boolean", { items: [], truncated: "yes" }],
    ["no items", { page: 1 }],
  ])("rejects whole a page with %s (shape)", (_why, body) => {
    expect(validApprovals(body, me)).toBeNull();
  });

  it.each([
    [401, /Votre connexion a expiré/],
    [503, /ne peuvent pas être lues/],
  ])("says a refused list (%i) in its own words", async (status, why) => {
    await openApprovals({ "GET /sessions": { status, body: "audit unavailable at 10.0.0.5" } });
    await waitFor(() => expect(document.body.textContent).toMatch(why));
    expect(document.body.textContent).not.toContain("10.0.0.5");
  });

  it.each([
    ["approve", "Approuver", "Approuver la demande", /La session devient active pour le demandeur/, "active", "Demande s1 approuvée : la session est active."],
    ["reject", "Rejeter", "Rejeter la demande", /Elle sera refusée définitivement/, "denied", "Demande s1 rejetée."],
  ])("decides (%s) only after a confirmation that names the request, with one request and no body", async (decision, button, confirmButton, consequence, status, done) => {
    const { calls } = await openApprovals({
      "GET /sessions": page([request("s1"), request("s2")]),
      [`POST /sessions/s1/${decision}`]: { body: request("s1", { status, decidedAt: new Date().toISOString() }) },
    });
    await waitFor(() => expect(items()).toHaveLength(2));
    fireEvent.click(screen.getByRole("button", { name: `${button} la demande s1` }));
    const confirm = screen.getByRole("group", { name: "Confirmer la décision sur la demande s1" });
    expect(confirm.textContent).toMatch(/acc_db1/);
    expect(confirm.textContent).toMatch(consequence);
    fireEvent.click(within(confirm).getByRole("button", { name: "Annuler" }));
    expect(decisions(calls)).toHaveLength(0);

    fireEvent.click(screen.getByRole("button", { name: `${button} la demande s1` }));
    const go = screen.getByRole("button", { name: confirmButton });
    act(() => { go.click(); go.click(); }); // two clicks in the same tick: one request
    expect(await screen.findByText(done)).toBeTruthy();
    expect(decisions(calls)).toEqual([expect.objectContaining({ method: "POST", path: `/sessions/s1/${decision}`, body: undefined, auth: `Bearer ${token}` })]);
    expect(items()).toHaveLength(1);
    expect(within(items()[0]).getByText("besoin s2")).toBeTruthy();
    expect(reads(calls)).toHaveLength(1);
  });

  it.each([
    ["an approval answered with another state", "approve", { body: request("s1", { status: "denied" }) }],
    ["a rejection answered with another state", "reject", { body: request("s1", { status: "active" }) }],
    ["an answer for another request", "approve", { body: request("s9", { status: "active" }) }],
    ["an answer that is not a session", "approve", { body: { ok: true } }],
    ["a server error", "approve", { status: 500, body: "boom" }],
    ["no answer at all", "approve", { fail: true }],
  ])("says it cannot tell what happened on %s, and reads the list again", async (_why, decision, answer) => {
    const { calls } = await openApprovals({ "GET /sessions": [page([request("s1")]), page([])], [`POST /sessions/s1/${decision}`]: answer as Answer });
    await waitFor(() => expect(items()).toHaveLength(1));
    fireEvent.click(screen.getByRole("button", { name: `${decision === "approve" ? "Approuver" : "Rejeter"} la demande s1` }));
    fireEvent.click(screen.getByRole("button", { name: decision === "approve" ? "Approuver la demande" : "Rejeter la demande" }));
    expect(await screen.findByText(/ne dit pas si la décision a été prise/)).toBeTruthy();
    await waitFor(() => expect(reads(calls)).toHaveLength(2));
    expect(decisions(calls)).toHaveLength(1);
  });

  it.each([
    [403, {}, /refuse cette décision/, 1],
    [403, {}, /il n'est pas ouvert à cette heure/, 1, { code: "access_conditions_not_met", message: "u_carol", unmet: ["time"] }],
    [429, { "Retry-After": "9" }, /réessayez dans 9 s/, 1],
    [503, {}, /La décision n'a pas été prise/, 1],
    [409, {}, /n'attend plus de décision/, 2],
    [404, {}, /n'existe plus/, 2],
  ])("says a refused decision (%i) in its own words, and never sends it again", async (status, headers, why, listReads, body: unknown = "approver u_carol lacks policy") => {
    const { calls } = await openApprovals({ "GET /sessions": [page([request("s1")]), page([])], "POST /sessions/s1/approve": { status, headers, body } });
    await waitFor(() => expect(items()).toHaveLength(1));
    fireEvent.click(screen.getByRole("button", { name: "Approuver la demande s1" }));
    fireEvent.click(screen.getByRole("button", { name: "Approuver la demande" }));
    await waitFor(() => expect(document.body.textContent).toMatch(why));
    await new Promise((r) => setTimeout(r, 30));
    expect(decisions(calls)).toHaveLength(1);
    expect(reads(calls)).toHaveLength(listReads);
    expect(document.body.textContent).not.toContain("u_carol");
    if (listReads === 1) expect(items()).toHaveLength(1); // still to decide
  });

  it("cancels the list read when the page is left", async () => {
    const { calls } = await openApprovals({ "GET /sessions": { hang: true } });
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Accueil"));
    expect(reads(calls)[0].signal?.aborted).toBe(true);
  });
});

// ADR-0228 (c3). The rule of the component is tested in the Admin UI (SessionCommandReviews.test.tsx);
// here, that the portal's page holds it, with the caller's identity and its own words.
describe("User Portal — the commands to approve", () => {
  const id = "a".repeat(32);
  const review = (over: Record<string, unknown> = {}) => ({ id, sessionId: "sess_1", accountId: "acc_db1", requesterId: "u_alice", rule: 1, program: "reboot", status: "pending", createdAt: soon, expiresAt: soon, revision: 1, ...over });

  it("reads a line, then approves it", async () => {
    const { calls } = await openApprovals({
      "GET /sessions": page([request("s1")]), "GET /command-reviews": [page([review()]), page([])],
      [`GET /command-reviews/${id}`]: { body: { ...review(), lines: ["sudo reboot"] } }, [`POST /command-reviews/${id}/approve`]: { body: review({ status: "approved" }) },
    });
    fireEvent.click(await screen.findByRole("button", { name: `Lire la commande ${id}` }));
    expect(await screen.findByText("sudo reboot")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: `Approuver la commande ${id}` }));
    expect(screen.getByText(/dans la session de u_alice sur acc_db1/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Approuver la ligne" }));
    expect(await screen.findByText(/Commande approuvée sur acc_db1/)).toBeTruthy();
    expect(calls.filter((c) => c.method === "POST" && c.path.startsWith("/command-reviews")).map((c) => [c.path, c.body, c.auth])).toEqual([[`/command-reviews/${id}/approve`, '{"revision":1}', `Bearer ${token}`]]);
    expect(items()).toHaveLength(1); // the session requests are still there
  });

  it("does not believe a list that holds the caller's own command", async () => {
    await openApprovals({ "GET /sessions": page([]), "GET /command-reviews": page([review({ requesterId: me })]) });
    expect(await screen.findByText(/commandes à approuver ne peuvent pas être lues/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: `Lire la commande ${id}` })).toBeNull();
  });

  it("keeps the session requests when the commands cannot be read", async () => {
    await openApprovals({ "GET /sessions": page([request("s1")]), "GET /command-reviews": { status: 503 } });
    await waitFor(() => expect(items()).toHaveLength(1));
  });
});
