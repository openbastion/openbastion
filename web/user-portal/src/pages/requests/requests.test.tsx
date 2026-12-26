import { describe, expect, it } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { App } from "../../app/App";
import type { MySession } from "../sessions/sessions";
import { timelineOf } from "./timeline";

// UP-03 (ADR-0075): a request on an account of the caller's catalogue (POST /sessions), checked
// by the form and decided by the Broker; then the caller's requests (GET /me/sessions) and the
// steps each went through, from what the API returned and nothing else. One request per click,
// never replayed; an answer that may hide a recorded request says to look before trying again.

type Answer = { status?: number; body?: unknown; headers?: Record<string, string>; fail?: boolean };
type Call = { method: string; path: string; body?: unknown };

function fakeApi(routes: Record<string, Answer | Answer[]>) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    calls.push({ method, path: input, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    const entry = routes[`${method} ${input}`] ?? routes[`${method} ${input.split("?")[0]}`];
    const r = Array.isArray(entry) ? (entry.length > 1 ? entry.shift() : entry[0]) : entry;
    if (!r) return new Response("not found", { status: 404 });
    if (r.fail) throw new TypeError("Failed to fetch");
    return new Response(r.body === undefined ? "" : typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200, headers: r.headers });
  });
  return { api, calls };
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const me = "u_alice";
const token = `${enc({ alg: "HS256" })}.${enc({ sub: me, username: "alice", roles: ["dba"], exp: 9999999999 })}.sig`;
const inAnHour = new Date(Date.now() + 3_600_000).toISOString().replace(/\.\d+Z$/, "Z");
const tenMinutesAgo = new Date(Date.now() - 600_000).toISOString().replace(/\.\d+Z$/, "Z");

const accounts = [
  { id: "acc_web", name: "Serveur web", protocol: "ssh", approvalRequired: false },
  { id: "acc_db1", name: "Base de prod", protocol: "rdp", approvalRequired: true },
];
const session = (id: string, over: Partial<MySession> & Record<string, unknown> = {}) => ({
  id, status: "active", protocol: "ssh", requestedBy: me, privilegedAccountId: "acc_web",
  justification: `pour ${id}`, breakGlass: false, expiresAt: inAnHour, ...over,
});
const empty = { body: { sessions: [], next: "" } };

async function openRequests(routes: Record<string, Answer | Answer[]>, catalogue: Answer = { body: { accounts, truncated: false } }) {
  const fake = fakeApi({ "POST /auth/login": { body: { accessToken: token } }, "GET /me/accounts": catalogue, "GET /me/sessions": empty, ...routes });
  const view = render(<App api={fake.api} />);
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  await screen.findByRole("heading", { name: "Mon espace" });
  fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Demandes"));
  await screen.findByRole("heading", { name: "Demander un accès" });
  return { ...fake, view };
}

function fill(account: string, justification: string, duration?: string, ticket?: string) {
  fireEvent.change(screen.getByLabelText("Compte"), { target: { value: account } });
  fireEvent.change(screen.getByLabelText("Justification"), { target: { value: justification } });
  if (duration !== undefined) fireEvent.change(screen.getByLabelText("Durée (minutes)"), { target: { value: duration } });
  if (ticket !== undefined) fireEvent.change(screen.getByLabelText("Référence d'approbation"), { target: { value: ticket } });
}
const send = () => fireEvent.click(screen.getByRole("button", { name: "Envoyer la demande" }));
const posts = (calls: Call[]) => calls.filter((c) => c.method === "POST" && c.path === "/sessions");
const listReads = (calls: Call[]) => calls.filter((c) => c.path.startsWith("/me/sessions"));

describe("User Portal — UP-03, access requests", () => {
  it("offers the catalogue's accounts only, and asks the reference only when the account requires it", async () => {
    await openRequests({});
    await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(1));
    const options = within(screen.getByLabelText("Compte")).getAllByRole("option").map((o) => (o as HTMLOptionElement).value);
    expect(options).toEqual(["", "acc_web", "acc_db1"]);
    expect(screen.queryByLabelText("Référence d'approbation")).toBeNull();
    fireEvent.change(screen.getByLabelText("Compte"), { target: { value: "acc_db1" } });
    expect(screen.getByLabelText("Référence d'approbation")).toBeTruthy();
    expect(screen.queryByText(/urgence/i)).toBeNull(); // no break-glass in the portal
  });

  it.each([
    ["no account", ["", "assez long pour passer"], "Choisissez un compte."],
    ["a short justification", ["acc_web", "  court   "], "La justification doit faire au moins 10 caractères."],
    ["no duration", ["acc_web", "assez long pour passer", ""], /nombre entier de minutes/],
    ["a duration of 0", ["acc_web", "assez long pour passer", "0"], /nombre entier de minutes/],
    ["a duration over the bound", ["acc_web", "assez long pour passer", "481"], /de 1 à 480/],
    ["a duration that is not whole", ["acc_web", "assez long pour passer", "1.5"], /nombre entier/],
    ["no reference where one is required", ["acc_db1", "assez long pour passer", "60", "   "], "Ce compte exige une référence d'approbation."],
  ])("says what is missing and sends nothing: %s", async (_why, args, message) => {
    const { calls } = await openRequests({});
    await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(1));
    fill(...(args as [string, string, string?, string?]));
    send();
    const error = await screen.findByText(message);
    const field = document.querySelector(`[aria-describedby~="${error.id}"]`);
    expect(field?.getAttribute("aria-invalid")).toBe("true");
    expect(posts(calls)).toHaveLength(0);
  });

  it("sends the account's own protocol and nothing it does not need, and says the access is granted", async () => {
    const { calls } = await openRequests({ "POST /sessions": { status: 201, body: session("s1") } });
    await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(1));
    fill("acc_web", "  redémarrer nginx après le correctif  ", "45");
    send();
    expect(await screen.findByText(/Accès accordé, jusqu'au/)).toBeTruthy();
    expect(posts(calls).map((c) => c.body)).toEqual([{ targetAccountId: "acc_web", protocol: "ssh", justification: "redémarrer nginx après le correctif", durationMinutes: 45 }]);
    expect((screen.getByLabelText("Justification") as HTMLTextAreaElement).value).toBe("");
    await waitFor(() => expect(listReads(calls)).toHaveLength(2)); // the list is read again
    fireEvent.click(screen.getByRole("button", { name: "Aller à mes sessions" }));
    expect(await screen.findByRole("heading", { name: "Mes sessions" })).toBeTruthy();
  });

  it("sends the reference an account requires, and says the request waits for a decision", async () => {
    const pending = session("s2", { status: "pending_approval", protocol: "rdp", privilegedAccountId: "acc_db1", approvalRequired: true, ticket: "CHG-1234" });
    const { calls } = await openRequests({
      "POST /sessions": { status: 201, body: pending },
      "GET /me/sessions": [empty, { body: { sessions: [pending], next: "" } }],
    });
    await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(1));
    fill("acc_db1", "migration du schéma de facturation", "120", "  CHG-1234 ");
    send();
    expect(await screen.findByText(/elle attend une décision, au plus tard le/)).toBeTruthy();
    expect(posts(calls)[0].body).toEqual({ targetAccountId: "acc_db1", protocol: "rdp", justification: "migration du schéma de facturation", durationMinutes: 120, ticket: "CHG-1234" });
    const timeline = await screen.findByRole("list", { name: "Étapes de la demande s2" });
    const steps = within(timeline).getAllByRole("listitem");
    expect(steps.map((s) => s.textContent?.replace(/\d.*$/, "").trim())).toEqual(["Demande enregistrée", "En attente d'une décision, au plus tard le"]);
    expect(steps[1].getAttribute("aria-current")).toBe("step");
    expect(steps[1].querySelector("time")?.getAttribute("dateTime")).toBe(inAnHour);
    expect(screen.getByText("CHG-1234")).toBeTruthy();
    expect(screen.getByText("Base de prod")).toBeTruthy();
  });

  it("sends one request for two submits in the same tick", async () => {
    const { calls } = await openRequests({ "POST /sessions": { status: 201, body: session("s1") } });
    await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(1));
    fill("acc_web", "assez long pour passer");
    const button = screen.getByRole("button", { name: "Envoyer la demande" });
    act(() => { button.click(); button.click(); });
    await screen.findByText(/Accès accordé/);
    expect(posts(calls)).toHaveLength(1);
  });

  it.each([
    [400, {}, /n'a pas le format attendu/],
    [403, {}, /ne vous autorisent pas cette demande/],
    [404, {}, /n'existe plus/],
    [409, {}, /pas encore reconnue/],
    [429, { "Retry-After": "12" }, /réessayez dans 12 s/],
    [429, {}, /nombre maximal de demandes en attente/],
    [503, {}, /n'a pas été acceptée/],
    [403, {}, /Accès refusé pour l'instant : il n'est pas ouvert à cette heure ; il n'est pas ouvert depuis ce réseau\./, { code: "access_conditions_not_met", message: "10.1.2.3", unmet: ["time", "network"] }],
  ])("says a refusal %i in its own words, keeps the form, and does not try again", async (status, headers, why, body: unknown = "breakglass disabled at 10.1.2.3") => {
    const { calls } = await openRequests({ "POST /sessions": { status, headers, body } });
    await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(1));
    fill("acc_web", "assez long pour passer");
    send();
    await waitFor(() => expect(document.body.textContent).toMatch(why));
    await new Promise((r) => setTimeout(r, 30));
    expect(posts(calls)).toHaveLength(1);
    expect(document.body.textContent).not.toContain("10.1.2.3");
    expect((screen.getByLabelText("Justification") as HTMLTextAreaElement).value).toBe("assez long pour passer");
  });

  it.each([
    ["a server error", { status: 500, body: "boom" }],
    ["no answer at all", { fail: true }],
    ["a session of another requester", { status: 201, body: session("s9", { requestedBy: "u_bob" }) }],
    ["a session on another account", { status: 201, body: session("s9", { privilegedAccountId: "acc_other" }) }],
    ["no session", { status: 201, body: { ok: true } }],
  ])("says it cannot tell whether the request was recorded on %s, and reads the list again", async (_why, answer) => {
    const { calls } = await openRequests({ "POST /sessions": answer as Answer });
    await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(1));
    fill("acc_web", "assez long pour passer");
    send();
    expect(await screen.findByText(/ne permet pas de savoir si la demande a été enregistrée/)).toBeTruthy();
    await waitFor(() => expect(listReads(calls)).toHaveLength(2));
    expect(posts(calls)).toHaveLength(1);
  });

  it("says a request denied at once", async () => {
    await openRequests({ "POST /sessions": { status: 201, body: session("s1", { status: "denied" }) } });
    await waitFor(() => expect(screen.getAllByRole("option").length).toBeGreaterThan(1));
    fill("acc_web", "assez long pour passer");
    send();
    expect(await screen.findByText(/refusée d'emblée/)).toBeTruthy();
  });

  it("lists the requests by view, renders them as text, and rejects a page outside the contract whole", async () => {
    const { calls, view } = await openRequests({
      "GET /me/sessions": [
        { body: { sessions: [session("s1", { status: "pending_approval", justification: "<img src=x onerror=alert(1)>" })], next: "" } },
        { body: { sessions: [session("s2", { status: "denied", requestedBy: "u_bob" })], next: "" } },
        { body: { sessions: [], next: "" } },
      ],
    });
    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(view.container.querySelector("img")).toBeNull();
    fireEvent.change(screen.getByLabelText("Afficher"), { target: { value: "denied" } });
    expect(await screen.findByText(/Vos sessions ne peuvent pas être lues/)).toBeTruthy();
    expect(screen.queryByText("pour s2")).toBeNull();
    fireEvent.change(screen.getByLabelText("Afficher"), { target: { value: "" } });
    expect(await screen.findByText("Aucune demande dans cette vue.")).toBeTruthy();
    expect(listReads(calls).map((c) => c.path)).toEqual([
      "/me/sessions?limit=50&status=pending_approval",
      "/me/sessions?limit=50&status=denied",
      "/me/sessions?limit=50",
    ]);
  });

  it("colours a request's status as the sessions list does", async () => {
    await openRequests({
      "GET /me/sessions": [
        { body: { sessions: [session("s1", { status: "pending_approval" })], next: "" } },
        { body: { sessions: [session("s2", { status: "denied" })], next: "" } },
      ],
    });
    const badge = async (id: string, label: string) => {
      const item = (await screen.findByRole("list", { name: `Étapes de la demande ${id}` })).closest("li") as HTMLElement;
      return within(item).getByText(label, { selector: "[data-slot=badge]" });
    };
    expect((await badge("s1", "En attente d'approbation")).getAttribute("data-tone")).toBe("info");
    fireEvent.change(screen.getByLabelText("Afficher"), { target: { value: "denied" } });
    expect((await badge("s2", "Refusée")).getAttribute("data-tone")).toBe("danger");
  });

  it.each([
    ["unavailable", { status: 503, body: "x" }, /Vos comptes ne peuvent pas être lus/],
    ["empty", { body: { accounts: [], truncated: false } }, /Aucune politique ne vous autorise/],
  ])("offers no form when the catalogue is %s", async (_why, catalogue, why) => {
    await openRequests({}, catalogue);
    await waitFor(() => expect(document.body.textContent).toMatch(why));
    expect(screen.queryByRole("button", { name: "Envoyer la demande" })).toBeNull();
  });

  it("keeps the form when the catalogue is truncated, and says what it misses", async () => {
    await openRequests({}, { body: { accounts, truncated: true } });
    expect(await screen.findByText(/Votre catalogue est tronqué/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Envoyer la demande" })).toBeTruthy();
  });

  it("draws each step from what the API returned, and no date it did not give", () => {
    const kinds = (over: Record<string, unknown>) => timelineOf(session("s", over) as MySession).map((s) => [s.kind, s.at ?? null, !!s.current]);
    expect(kinds({ status: "active" })).toEqual([["requested", null, false], ["active", inAnHour, true]]);
    expect(kinds({ status: "active", decidedAt: tenMinutesAgo })).toEqual([["requested", null, false], ["approved", tenMinutesAgo, false], ["active", inAnHour, true]]);
    expect(kinds({ status: "denied", decidedAt: tenMinutesAgo })).toEqual([["requested", null, false], ["rejected", tenMinutesAgo, true]]);
    expect(kinds({ status: "denied" })).toEqual([["requested", null, false], ["denied", null, true]]);
    expect(kinds({ status: "expired" })).toEqual([["requested", null, false], ["expired", inAnHour, true]]);
    expect(kinds({ status: "terminated", decidedAt: tenMinutesAgo })).toEqual([["requested", null, false], ["approved", tenMinutesAgo, false], ["terminated", null, true]]);
    expect(kinds({ status: "pending_approval", breakGlass: true })).toEqual([["requested", null, false], ["breakGlass", null, false], ["waiting", inAnHour, true]]);
  });
});
