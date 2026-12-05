import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { App } from "../../app/App";
import { activityPeriod, ClockMarginMs, validActivity } from "./activity";

// UP-06, activity (ADR-0163): GET /me/activity over the last 7 or 30 days, read strictly, with
// what is not there said on the page.

type Answer = { status?: number; body?: unknown; headers?: Record<string, string>; fail?: boolean };
type Call = { method: string; path: string; auth?: string };

function fakeApi(routes: Record<string, Answer | Answer[]>) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    const headers = (init?.headers ?? {}) as Record<string, string>;
    calls.push({ method, path: input, auth: headers["Authorization"] });
    const entry = routes[`${method} ${input}`] ?? routes[`${method} ${input.split("?")[0]}`];
    const r = Array.isArray(entry) ? (entry.length > 1 ? entry.shift() : entry[0]) : entry;
    if (!r) return new Response("not found", { status: 404 });
    if (r.fail) throw new TypeError("Failed to fetch");
    return new Response(r.body === undefined ? "" : typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200, headers: r.headers });
  });
  return { api, calls };
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const token = `${enc({ alg: "HS256" })}.${enc({ sub: "u_alice", username: "alice", roles: ["dba"], exp: 9999999999 })}.sig`;

const event = (id: string, at: string, over: Record<string, unknown> = {}) => ({ id, at, action: "session.create", result: "success", resourceType: "session", resourceId: `session_${id}`, ...over });
const activity = (events: unknown[], over: Record<string, unknown> = {}) => ({ from: "2026-11-28T00:00:00Z", to: "2026-12-05T00:00:00Z", asOf: "2026-12-05T00:00:01Z", events, truncated: false, ...over });

async function openActivity(routes: Record<string, Answer | Answer[]>) {
  const fake = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": { body: { accounts: [], truncated: false } }, ...routes });
  render(<App api={fake.api} />);
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  await screen.findByRole("heading", { name: "Mon espace" });
  fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Activité"));
  await screen.findByRole("heading", { name: "Mon activité" });
  return fake;
}

const reads = (calls: Call[]) => calls.filter((c) => c.path.startsWith("/me/activity"));
const rows = () => (screen.queryByRole("table") ? within(screen.getByRole("table")).getAllByRole("row").slice(1) : []);

describe("User Portal — UP-06, activity", () => {
  it("shows the last 7 days, newest first, with known actions named and unknown ones as they are", async () => {
    const { calls } = await openActivity({
      "GET /me/activity": { body: activity([
        event("e3", "2026-12-04T17:02:11Z", { action: "auth.login_refused", result: "failure", resourceType: "login", resourceId: "alice" }),
        event("e2", "2026-12-04T16:40:03Z"),
        event("e1", "2026-12-03T08:00:00Z", { action: "some.future_action", resourceType: "thing", resourceId: "t1" }),
      ]) },
    });
    await waitFor(() => expect(rows()).toHaveLength(3));
    const [first, second, third] = rows();
    expect(first.textContent).toMatch(/Connexion refusée sous votre nom.*Refusée ou échouée.*nom de connexion.*alice/);
    expect(second.textContent).toMatch(/Session demandée.*Réussie.*session.*session_e2/);
    expect(within(third).getByText("some.future_action").tagName).toBe("CODE");
    expect(first.querySelector("time")?.getAttribute("dateTime")).toBe("2026-12-04T17:02:11Z");
    expect(screen.getByText(/N'y figurent pas les gestes d'autres personnes/)).toBeTruthy();
    expect(screen.getByText(/elles n'y sont pas toutes/)).toBeTruthy();
    // One read for one period: a page that read again at each render would show here.
    await new Promise((r) => setTimeout(r, 50));
    expect(reads(calls)).toHaveLength(1);
    const [read] = reads(calls);
    expect(read.auth).toBe(`Bearer ${token}`);
    const q = new URLSearchParams(read.path.split("?")[1]);
    expect([...q.keys()].sort()).toEqual(["from", "to"]);
    const span = Date.parse(q.get("to")!) - Date.parse(q.get("from")!);
    expect(span).toBe(7 * 24 * 3600_000);
    expect(Date.parse(q.get("to")!)).toBeLessThanOrEqual(Date.now() - ClockMarginMs + 1000);
  });

  it("reads 30 days when asked, and says when the list is truncated", async () => {
    const { calls } = await openActivity({
      "GET /me/activity": [{ body: activity([event("e1", "2026-12-04T16:40:03Z")]) }, { body: activity([event("e1", "2026-12-04T16:40:03Z")], { truncated: true }) }],
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.change(screen.getByLabelText("Période"), { target: { value: "30" } });
    await screen.findByText(/Seuls les 200 événements les plus récents/);
    const last = reads(calls).at(-1)!;
    const q = new URLSearchParams(last.path.split("?")[1]);
    expect(Date.parse(q.get("to")!) - Date.parse(q.get("from")!)).toBe(30 * 24 * 3600_000);
    expect(screen.getByRole("table").querySelector("caption")?.textContent).toMatch(/30 derniers jours/);
  });

  it("says nothing happened when nothing did", async () => {
    await openActivity({ "GET /me/activity": { body: activity([]) } });
    expect(await screen.findByText("Aucune activité sur les 7 derniers jours.")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  for (const [name, answer, message] of [
    ["an expired token", { status: 401, body: "unauthorized" }, /Votre connexion a expiré/],
    ["a busy server", { status: 429, body: "activity_busy", headers: { "Retry-After": "7" } }, /réessayez dans 7 s/],
    ["a refused period", { status: 400, body: "bad period" }, /l'horloge de votre poste est peut-être en avance/],
    ["an unverifiable chain", { status: 503, body: "activity unavailable" }, /la chaîne d'audit n'a pas pu être vérifiée/],
    ["a network failure", { fail: true }, /ne peut pas être lue pour l'instant/],
    ["an answer out of contract", { body: activity([event("e1", "2026-12-04T16:40:03Z", { details: { address: "203.0.113.9" } })]) }, /ne peut pas être lue pour l'instant/],
  ] as const) {
    it(`says what happened on ${name}, and shows no list`, async () => {
      await openActivity({ "GET /me/activity": answer as Answer });
      expect(await screen.findByText(message)).toBeTruthy();
      expect(screen.queryByRole("table")).toBeNull();
      expect(document.body.textContent).not.toContain("203.0.113.9");
    });
  }
});

describe("validActivity", () => {
  const ok = activity([event("e2", "2026-12-04T16:40:03Z"), event("e1", "2026-12-03T08:00:00Z")]);
  it("accepts the contract", () => {
    expect(validActivity(ok)?.events.map((e) => e.id)).toEqual(["e2", "e1"]);
    expect(validActivity(activity([]))?.events).toEqual([]);
    expect(validActivity(activity(Array.from({ length: 200 }, (_, i) => event(`e${i}`, "2026-12-04T16:40:03Z"))))?.events).toHaveLength(200);
  });
  const cases: Record<string, unknown> = {
    "not an object": [],
    "an extra field": { ...ok, actorId: "u_bob" },
    "no truncated": (({ truncated: _, ...r }) => r)(ok),
    "truncated not a boolean": { ...ok, truncated: "no" },
    "a bad asOf": { ...ok, asOf: "yesterday" },
    "201 events": activity(Array.from({ length: 201 }, (_, i) => event(`e${i}`, "2026-12-04T16:40:03Z"))),
    "an event with details": activity([event("e1", "2026-12-04T16:40:03Z", { details: {} })]),
    "an event without its resource": activity([(({ resourceId: _, ...r }) => r)(event("e1", "2026-12-04T16:40:03Z"))]),
    "an odd result": activity([event("e1", "2026-12-04T16:40:03Z", { result: "maybe" })]),
    "an empty action": activity([event("e1", "2026-12-04T16:40:03Z", { action: "" })]),
    "a long resource": activity([event("e1", "2026-12-04T16:40:03Z", { resourceId: "x".repeat(257) })]),
    "the same event twice": activity([event("e1", "2026-12-04T16:40:03Z"), event("e1", "2026-12-03T16:40:03Z")]),
    "the oldest first": activity([event("e1", "2026-12-03T08:00:00Z"), event("e2", "2026-12-04T16:40:03Z")]),
  };
  for (const [name, v] of Object.entries(cases)) {
    it(`rejects ${name}`, () => expect(validActivity(v)).toBeNull());
  }
  it("ends the period before the page's clock, by the margin", () => {
    const now = Date.parse("2026-12-05T12:00:00Z");
    expect(activityPeriod(7, now)).toEqual({ from: "2026-11-28T11:59:50.000Z", to: "2026-12-05T11:59:50.000Z" });
  });
});
