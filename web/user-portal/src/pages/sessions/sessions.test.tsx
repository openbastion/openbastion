import { describe, expect, it } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { App } from "../../app/App";
import { loadOwnSession, validPage, validTicket, validShadowRequestNotice } from "./sessions";

// UP-04 (ADR-0075): the caller's sessions from GET /me/sessions (ADR-0161), connecting an SSH
// session (POST /sessions/{id}/connect: a one-time ticket, shown and never kept) and terminating
// one (DELETE /sessions/{id}) after a confirmation that names it. A page outside the contract is
// rejected whole; every refusal is said in the portal's words; no mutation is replayed on its own.

type Answer = { status?: number; body?: unknown; headers?: Record<string, string> };
type Handler = ((signal?: AbortSignal) => Promise<Answer> | Answer);
type Call = { method: string; path: string; auth?: string; body?: unknown; signal?: AbortSignal };

function fakeApi(routes: Record<string, Handler | Answer | (Handler | Answer)[]>) {
  const calls: Call[] = [];
  const api = new Api(async (input, init) => {
    const method = init?.method ?? "GET";
    const headers = (init?.headers ?? {}) as Record<string, string>;
    const signal = init?.signal ?? undefined;
    calls.push({ method, path: input, auth: headers["Authorization"], body: init?.body, signal });
    // A route is matched on its path without the query, which the test reads from calls.
    const entry = routes[`${method} ${input}`] ?? routes[`${method} ${input.split("?")[0]}`];
    const h = Array.isArray(entry) ? entry.shift() : entry;
    if (!h) return new Response("not found", { status: 404 });
    const r = await new Promise<Answer>((resolve, reject) => {
      signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
      Promise.resolve(typeof h === "function" ? h(signal) : h).then(resolve, reject);
    });
    return new Response(r.body === undefined ? "" : typeof r.body === "string" ? r.body : JSON.stringify(r.body), { status: r.status ?? 200, headers: r.headers });
  });
  return { api, calls };
}

const enc = (o: unknown) => btoa(JSON.stringify(o)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const me = "u_alice";
const token = `${enc({ alg: "HS256" })}.${enc({ sub: me, username: "alice", roles: ["dba"], exp: 9999999999 })}.sig`;
const inAnHour = new Date(Date.now() + 3_600_000).toISOString().replace(/\.\d+Z$/, "Z");

const session = (id: string, over: Record<string, unknown> = {}) => ({
  id, status: "active", protocol: "ssh", requestedBy: me, privilegedAccountId: "acc_db1",
  justification: `ticket ${id}`, breakGlass: false, expiresAt: inAnHour, ...over,
});

const base = {
  "POST /auth/login": { body: { accessToken: token } },
  "GET /me/accounts": { body: { accounts: [{ id: "acc_db1", name: "Base de prod", protocol: "ssh", approvalRequired: false }], truncated: false } },
  "GET /me/sessions?limit=100&status=active": { body: { sessions: [], next: "" } },
};

async function openSessions(routes: Record<string, Handler | Answer | (Handler | Answer)[]>) {
  const fake = fakeApi({ ...base, ...routes });
  const view = render(<App api={fake.api} />);
  fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
  fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
  fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
  fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
  await screen.findByText(/1 compte utilisable/);
  fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Sessions"));
  await screen.findByRole("heading", { name: "Mes sessions" });
  return { ...fake, view };
}

const rows = () => screen.queryAllByRole("row").slice(1);
const sessionCalls = (calls: Call[]) => calls.filter((c) => c.path.startsWith("/me/sessions") && !c.path.includes("limit=100"));

describe("User Portal — UP-04, sessions", () => {
  // ADR-0207: a session an administrator opened for the caller is the caller's, to end as well.
  it("lists and ends a session opened for the caller by an administrator", async () => {
    const launched = session("s1", { requestedBy: "u_admin", onBehalfOf: me });
    const { calls } = await openSessions({
      "GET /me/sessions": { body: { sessions: [launched], next: "" } },
      "DELETE /sessions/s1": { body: { ...launched, status: "terminated" } },
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    expect(within(rows()[0]).getByText("Ouverte par un administrateur")).toBeTruthy();
    expect(within(rows()[0]).getByText(/Ouverte pour vous par/).textContent).toContain("u_admin");
    const reads = sessionCalls(calls).length;
    fireEvent.click(within(rows()[0]).getByRole("button", { name: /Terminer/ }));
    fireEvent.click(await screen.findByRole("button", { name: /Confirmer|Terminer la session/ }));
    await waitFor(() => expect(within(rows()[0]).getByText("Terminée")).toBeTruthy());
    expect(sessionCalls(calls)).toHaveLength(reads); // the server's answer was the caller's: no second read
  });

  it("reads one session opened for the caller, and none they opened for somebody else", async () => {
    const read = (over: Record<string, unknown>) =>
      loadOwnSession(fakeApi({ "GET /sessions/s1": { body: session("s1", over) } }).api, me, "s1", new AbortController().signal);
    expect(await read({ requestedBy: "u_admin", onBehalfOf: me })).toMatchObject({ id: "s1", requestedBy: "u_admin", onBehalfOf: me });
    expect(await read({ requestedBy: me, onBehalfOf: "u_bob" })).toBe("missing");
  });

  it("lists the caller's sessions, filters them by state, and pages back", async () => {
    const { calls } = await openSessions({
      "GET /me/sessions": [
        { body: { sessions: [session("s3"), session("s2", { status: "pending_approval", approvalRequired: true }), session("s1", { status: "terminated", protocol: "rdp", breakGlass: true })], next: "cur-1" } },
        { body: { sessions: [session("s0", { status: "denied", privilegedAccountId: "acc_gone" })], next: "" } },
        { body: { sessions: [session("s3")], next: "" } },
        { body: { sessions: [], next: "" } },
      ],
    });
    await waitFor(() => expect(rows()).toHaveLength(3));
    expect(screen.queryByText("Ouverte par un administrateur")).toBeNull();
    const [active, pending, ended] = rows();
    expect(within(active).getByText("Base de prod")).toBeTruthy(); // the catalogue's name, as a label
    expect(within(active).getByText("Active")).toBeTruthy();
    expect(within(active).getByText(/minutes restantes/)).toBeTruthy();
    expect(within(active).getByRole("button", { name: "Se connecter à la session sur Base de prod" })).toBeTruthy();
    expect(within(pending).getByText("En attente d'approbation")).toBeTruthy();
    expect(within(pending).getByText("Sur approbation")).toBeTruthy();
    // Its identifier opens the session's own page; the actions a session allows are absent.
    expect(within(pending).queryByRole("button", { name: /Se connecter|Terminer la session/ })).toBeNull();
    expect(within(ended).getByText("Terminée")).toBeTruthy();
    expect(within(ended).getByText("Urgence")).toBeTruthy();
    expect(within(ended).queryByRole("button", { name: /Se connecter|Terminer la session/ })).toBeNull();
    expect(active.querySelector("time")?.getAttribute("dateTime")).toBe(inAnHour);

    fireEvent.click(screen.getByRole("button", { name: "Afficher les sessions plus anciennes" }));
    await waitFor(() => expect(rows()).toHaveLength(4));
    expect(within(rows()[3]).getByText("acc_gone")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Afficher les sessions plus anciennes" })).toBeNull();

    fireEvent.change(screen.getByLabelText("État"), { target: { value: "active" } });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.change(screen.getByLabelText("État"), { target: { value: "expired" } });
    expect(await screen.findByText("Aucune session dans cet état.")).toBeTruthy();

    expect(sessionCalls(calls).map((c) => c.path)).toEqual([
      "/me/sessions?limit=50",
      "/me/sessions?limit=50&before=cur-1",
      "/me/sessions?limit=50&status=active",
      "/me/sessions?limit=50&status=expired",
    ]);
    expect(sessionCalls(calls).every((c) => c.auth === `Bearer ${token}`)).toBe(true);
  });

  it("renders every value as text", async () => {
    const { view } = await openSessions({ "GET /me/sessions": { body: { sessions: [session("s1", { justification: "<img src=x onerror=alert(1)>", protocol: "<b>ssh</b>" })], next: "" } } });
    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(view.container.querySelector("img, b")).toBeNull();
  });

  it.each([
    ["a session of another requester", { sessions: [session("s1"), session("s2", { requestedBy: "u_bob" })], next: "" }],
    ["a session the caller opened for somebody else", { sessions: [session("s1", { onBehalfOf: "u_bob" })], next: "" }],
    ["a beneficiary that is not a name", { sessions: [session("s1", { onBehalfOf: "" })], next: "" }],
    ["a state the contract does not have", { sessions: [session("s1", { status: "paused" })], next: "" }],
    ["the same session twice", { sessions: [session("s1"), session("s1")], next: "" }],
    ["a session without a deadline", { sessions: [{ ...session("s1"), expiresAt: undefined }], next: "" }],
    ["an unreadable deadline", { sessions: [session("s1", { expiresAt: "tomorrow" })], next: "" }],
    ["a breakGlass that is not a boolean", { sessions: [session("s1", { breakGlass: "no" })], next: "" }],
    ["more sessions than asked", { sessions: Array.from({ length: 51 }, (_, i) => session(`s${i}`)), next: "" }],
    ["no next", { sessions: [] }],
    ["a reference longer than the contract allows", { sessions: [session("s1", { ticket: "T".repeat(129) })], next: "" }],
    ["an unreadable decision date", { sessions: [session("s1", { decidedAt: "yesterday" })], next: "" }],
    ["an array", []],
  ])("rejects whole a page with %s: no partial list", async (_why, body) => {
    expect(validPage(body, me, 50)).toBeNull();
    await openSessions({ "GET /me/sessions": { body } });
    expect((await screen.findByRole("alert")).textContent).toBe("Vos sessions ne peuvent pas être lues pour l'instant. Réessayez plus tard.");
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("hides the whole list when a later page is outside the contract", async () => {
    await openSessions({
      "GET /me/sessions": [
        { body: { sessions: [session("s2")], next: "cur" } },
        { body: { sessions: [session("s1", { requestedBy: "u_bob" })], next: "" } },
      ],
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.click(screen.getByRole("button", { name: "Afficher les sessions plus anciennes" }));
    expect(await screen.findByText(/Vos sessions ne peuvent pas être lues/)).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it.each([
    [503, "row sess-9 not attested at 10.0.0.9", /Vos sessions ne peuvent pas être lues/],
    [400, "this cursor is not one a page gave", /Vos sessions ne peuvent pas être lues/],
    [401, "token expired", /Votre connexion a expiré/],
  ])("says a refused list (%i) in its own words", async (status, body, why) => {
    await openSessions({ "GET /me/sessions": { status, body } });
    await waitFor(() => expect(document.body.textContent).toMatch(why));
    expect(document.body.textContent).not.toMatch(/10\.0\.0\.9|cursor|token expired/);
  });

  it("connects an SSH session: one request, a one-time ticket shown and never kept", async () => {
    const ticket = "tkt-7f3a-one-time";
    const { calls } = await openSessions({
      "GET /me/sessions": { body: { sessions: [session("s1"), session("s2", { protocol: "vnc" })], next: "" } },
      "POST /sessions/s1/connect": { body: { protocol: "ssh", proxyEndpoint: "localhost:2222", ticket, expiresAt: inAnHour } },
    });
    await waitFor(() => expect(rows()).toHaveLength(2));
    expect(within(rows()[1]).queryByRole("button", { name: /Se connecter/ })).toBeNull(); // a screen opens instead (UP-05)
    expect(within(rows()[1]).getByRole("button", { name: /Ouvrir l'écran/ })).toBeTruthy();
    const connect = within(rows()[0]).getByRole("button", { name: /Se connecter/ });
    // Two clicks in the same tick, before React renders the button disabled: one request.
    act(() => { connect.click(); connect.click(); });
    const panel = await screen.findByRole("region", { name: "Connexion SSH" });
    expect(within(panel).getByText("ssh -p 2222 localhost")).toBeTruthy();
    expect(within(panel).getByTestId("ssh-ticket").textContent).toBe(ticket);
    // One column inside the notice's row: title, details and commands are not squeezed side by side.
    expect(panel.children).toHaveLength(1);
    expect(panel.firstElementChild?.getAttribute("data-slot")).toBe("session-ticket");
    expect(panel.firstElementChild?.className.split(" ")).toEqual(expect.arrayContaining(["grid", "min-w-0", "flex-1"]));
    // How to transfer files, on the same host and port (ADR-0170), and what is kept of them.
    const transfers = within(panel).getByRole("region", { name: "Transférer des fichiers" });
    for (const command of [
      "sftp -P 2222 localhost",
      "scp -P 2222 <fichier> localhost:<chemin>",
      "scp -P 2222 localhost:<chemin> <fichier>",
      "rsync -a -e 'ssh -p 2222' <dossier>/ localhost:<chemin>/",
    ]) expect(within(transfers).getByText(command)).toBeTruthy();
    expect(transfers.textContent).toMatch(/ne sert qu'une connexion/);
    expect(transfers.textContent).toMatch(/nom, sa taille et son empreinte \(SHA-256\)/);
    expect(transfers.textContent).toMatch(/contenu n'est jamais gardé/);
    expect(transfers.textContent).toMatch(/ne figurent pas dans « Mon activité »/);
    expect(transfers.textContent).not.toContain(ticket); // the ticket is shown once, in its own place
    const connects = calls.filter((c) => c.path === "/sessions/s1/connect");
    expect(connects).toHaveLength(1);
    expect(connects[0]).toMatchObject({ method: "POST", auth: `Bearer ${token}`, body: undefined });
    // Never in storage, a cookie or the URL.
    for (const store of [window.localStorage, window.sessionStorage]) {
      for (let i = 0; i < store.length; i++) expect(store.getItem(store.key(i)!) ?? "").not.toContain(ticket);
    }
    expect(document.cookie).not.toContain(ticket);
    expect(window.location.href).not.toContain(ticket);
    // Hidden on demand; gone when the page is left.
    fireEvent.click(within(panel).getByRole("button", { name: "Masquer le ticket" }));
    expect(screen.queryByText(ticket)).toBeNull();
    fireEvent.click(within(rows()[0]).getByRole("button", { name: /Se connecter/ }));
    await screen.findByText(ticket);
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Accueil"));
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Sessions"));
    await waitFor(() => expect(rows()).toHaveLength(2));
    expect(screen.queryByText(ticket)).toBeNull();
  });

  it("drops the ticket when it expires", async () => {
    const soon = new Date(Date.now() + 150).toISOString();
    await openSessions({
      "GET /me/sessions": { body: { sessions: [session("s1")], next: "" } },
      "POST /sessions/s1/connect": { body: { proxyEndpoint: "bastion.example:2222", ticket: "tkt-short", expiresAt: soon } },
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.click(within(rows()[0]).getByRole("button", { name: /Se connecter/ }));
    await screen.findByText("tkt-short");
    await waitFor(() => expect(screen.queryByText("tkt-short")).toBeNull(), { timeout: 2000 });
  });

  it.each([
    ["a screen attach", { protocol: "rdp", attach: "/sessions/s1/screen", attachId: "a".repeat(32), expiresAt: inAnHour }],
    ["an endpoint that is not host:port", { proxyEndpoint: "https://evil.example/x", ticket: "t", expiresAt: inAnHour }],
    ["a port out of range", { proxyEndpoint: "localhost:70000", ticket: "t", expiresAt: inAnHour }],
    ["no ticket", { proxyEndpoint: "localhost:2222", expiresAt: inAnHour }],
    ["no deadline", { proxyEndpoint: "localhost:2222", ticket: "t" }],
    ["a protocol other than ssh, even with a ticket", { protocol: "vnc", proxyEndpoint: "localhost:2222", ticket: "t", expiresAt: inAnHour }],
    ["an endpoint with a path before the port", { proxyEndpoint: "evil.example/x:2222", ticket: "t", expiresAt: inAnHour }],
    ["an endpoint with a user", { proxyEndpoint: "root@evil.example:2222", ticket: "t", expiresAt: inAnHour }],
    ["an empty ticket", { proxyEndpoint: "localhost:2222", ticket: "", expiresAt: inAnHour }],
  ])("shows no connection for an answer with %s", async (_why, body) => {
    expect(validTicket(body)).toBeNull();
    await openSessions({ "GET /me/sessions": { body: { sessions: [session("s1")], next: "" } }, "POST /sessions/s1/connect": { body } });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.click(within(rows()[0]).getByRole("button", { name: /Se connecter/ }));
    expect(await screen.findByText(/sans ticket SSH lisible/)).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Connexion SSH" })).toBeNull();
  });

  it.each([
    [409, {}, /ne peut pas être connectée dans son état/],
    [429, { "Retry-After": "7" }, /réessayez dans 7 s/],
    [503, {}, /Rien n'a été ouvert/],
    [403, {}, /Le serveur refuse cette action/],
    [500, {}, /Réponse inattendue du serveur/],
    [403, {}, /un appareil de confiance ne suffit pas/, { code: "access_conditions_not_met", message: "10.0.0.4", unmet: ["second_factor"] }],
    [403, {}, /Le serveur refuse cette action/, { code: "access_conditions_not_met", message: "10.0.0.4", unmet: ["country"] }],
  ])("says a refused connection (%i) in its own words, and does not try again", async (status, headers, why, body: unknown = "recording unavailable at 10.0.0.4") => {
    const { calls } = await openSessions({
      "GET /me/sessions": { body: { sessions: [session("s1")], next: "" } },
      "POST /sessions/s1/connect": { status, headers, body },
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.click(within(rows()[0]).getByRole("button", { name: /Se connecter/ }));
    await waitFor(() => expect(document.body.textContent).toMatch(why));
    await new Promise((r) => setTimeout(r, 50));
    expect(calls.filter((c) => c.path === "/sessions/s1/connect")).toHaveLength(1);
    expect(document.body.textContent).not.toContain("10.0.0.4");
  });

  it("terminates a session only after a confirmation that names it, and drops its ticket", async () => {
    const { calls } = await openSessions({
      "GET /me/sessions": { body: { sessions: [session("s1")], next: "" } },
      "POST /sessions/s1/connect": { body: { proxyEndpoint: "localhost:2222", ticket: "tkt-s1", expiresAt: inAnHour } },
      "DELETE /sessions/s1": { body: session("s1", { status: "terminated" }) },
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.click(within(rows()[0]).getByRole("button", { name: /Se connecter/ }));
    await screen.findByText("tkt-s1");
    fireEvent.click(within(rows()[0]).getByRole("button", { name: "Terminer la session sur Base de prod" }));
    const confirm = screen.getByRole("group", { name: "Confirmer la terminaison de la session sur Base de prod" });
    expect(confirm.textContent).toMatch(/connexions ouvertes seront coupées/);
    fireEvent.click(within(confirm).getByRole("button", { name: "Annuler" }));
    expect(calls.filter((c) => c.method === "DELETE")).toHaveLength(0);

    fireEvent.click(within(rows()[0]).getByRole("button", { name: "Terminer la session sur Base de prod" }));
    fireEvent.click(screen.getByRole("button", { name: "Terminer la session" }));
    expect(await screen.findByText("La session s1 est terminée.")).toBeTruthy();
    expect(within(rows()[0]).getByText("Terminée")).toBeTruthy();
    expect(within(rows()[0]).queryByRole("button", { name: /Se connecter|Terminer la session/ })).toBeNull();
    expect(screen.queryByText("tkt-s1")).toBeNull();
    expect(calls.filter((c) => c.method === "DELETE").map((c) => c.path)).toEqual(["/sessions/s1"]);
  });

  it("says a termination that did not happen, keeps the session active, and does not try again", async () => {
    const { calls } = await openSessions({
      "GET /me/sessions": { body: { sessions: [session("s1")], next: "" } },
      "DELETE /sessions/s1": { status: 503, body: "proxy did not confirm" },
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.click(within(rows()[0]).getByRole("button", { name: /Terminer la session sur/ }));
    fireEvent.click(screen.getByRole("button", { name: "Terminer la session" }));
    expect(await screen.findByText(/n'a pas été terminée : elle reste ouverte/)).toBeTruthy();
    expect(within(rows()[0]).getByText("Active")).toBeTruthy();
    await new Promise((r) => setTimeout(r, 50));
    expect(calls.filter((c) => c.method === "DELETE")).toHaveLength(1);
  });

  it("reads the list again when the session had already ended (409)", async () => {
    const { calls } = await openSessions({
      "GET /me/sessions": [{ body: { sessions: [session("s1")], next: "" } }, { body: { sessions: [session("s1", { status: "expired" })], next: "" } }],
      "DELETE /sessions/s1": { status: 409, body: "not active" },
    });
    await waitFor(() => expect(rows()).toHaveLength(1));
    fireEvent.click(within(rows()[0]).getByRole("button", { name: /Terminer la session sur/ }));
    fireEvent.click(screen.getByRole("button", { name: "Terminer la session" }));
    expect(await screen.findByText(/n'est plus active/)).toBeTruthy();
    await waitFor(() => expect(within(rows()[0]).getByText("Expirée")).toBeTruthy());
    expect(sessionCalls(calls)).toHaveLength(2);
  });

  it("cancels the list read when the page is left", async () => {
    const { calls } = await openSessions({ "GET /me/sessions": () => new Promise<Answer>(() => {}) });
    fireEvent.click(within(screen.getByRole("navigation", { name: "Rubriques" })).getByText("Accueil"));
    expect(sessionCalls(calls)[0].signal?.aborted).toBe(true);
  });
});


describe("User Portal — ADR-0205 notification-only Shadow banner",()=>{
  const requestId="shd_"+"a".repeat(32);
  const request={request:{id:requestId,sessionId:"s1",observerUserId:"u_bob",requesterUserId:me,accountId:"acc_db1",protocol:"rdp",status:"notification_required",consentMode:"notification_only",justification:"Investigate INC-52",ticketReference:"INC-52",durationMinutes:30,requestedAt:inAnHour,expiresAt:inAnHour}};
  it("shows a persistent banner and acknowledges only after it is rendered",async()=>{
    const {calls}=await openSessions({
      "GET /me/sessions":{body:{sessions:[session("s1",{protocol:"rdp"})],next:""}},
      "GET /me/sessions?limit=100&status=active":{body:{sessions:[session("s1",{protocol:"rdp"})],next:""}},
      "GET /sessions/s1/shadow-requests":{body:request},
      [`POST /sessions/s1/shadow-requests/${requestId}/notification-ack`]:{body:{changed:true}},
    });
    expect(await screen.findByText("Observation Shadow en lecture seule")).toBeTruthy();
    expect(screen.getByText(/Investigate INC-52/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button",{name:"J'ai vu cette notification"}));
    await screen.findByText(/Notification affichée/);
    expect(screen.getByText("Observation Shadow en lecture seule")).toBeTruthy();
    expect(screen.queryByRole("button",{name:"J'ai vu cette notification"})).toBeNull();
    const ack=calls.find(c=>c.method==="POST"&&c.path===`/sessions/s1/shadow-requests/${requestId}/notification-ack`);
    expect(ack).toBeTruthy();expect(ack?.body).toBeUndefined();
  });

  it("lets the requester revoke an active observation without ending the target session",async()=>{
    const active={request:{...request.request,status:"active",consentMode:"explicit"}};
    const {calls}=await openSessions({
      "GET /me/sessions":{body:{sessions:[session("s1",{protocol:"rdp"})],next:""}},
      "GET /me/sessions?limit=100&status=active":{body:{sessions:[session("s1",{protocol:"rdp"})],next:""}},
      "GET /sessions/s1/shadow-requests":{body:active},
      [`POST /sessions/s1/shadow-requests/${requestId}/end`]:{body:{changed:true}},
    });
    expect(await screen.findByText(/Une observation en lecture seule est en cours/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button",{name:"Arrêter l'observation"}));
    await waitFor(()=>expect(screen.queryByText("Observation Shadow en lecture seule")).toBeNull());
    const end=calls.find(c=>c.method==="POST"&&c.path===`/sessions/s1/shadow-requests/${requestId}/end`);
    expect(end).toBeTruthy();expect(end?.body).toBeUndefined();
    expect(calls.some(c=>c.method==="DELETE"&&c.path==="/sessions/s1")).toBe(false);
  });

  it("accepts explicit-consent notices but rejects cross-requester and non-screen projections",()=>{
    const target={id:"s1",protocol:"rdp"} as const;
    expect(validShadowRequestNotice(request,target,me)?.status).toBe("notification_required");
    const explicit={request:{...request.request,consentMode:"explicit",status:"pending_consent"}};
    expect(validShadowRequestNotice(explicit,target,me)?.status).toBe("pending_consent");
    expect(validShadowRequestNotice({...explicit,request:{...explicit.request,requesterUserId:"u_eve"}},target,me)).toBeNull();
    expect(validShadowRequestNotice(explicit,{id:"s1",protocol:"ssh"},me)).toBeNull();
    expect(validShadowRequestNotice({request:null},target,me)).toBeNull();
    expect(validShadowRequestNotice({...explicit,request:{...explicit.request,status:"notification_required"}},target,me)).toBeNull();
  });

  it("requires the requester to explicitly approve or deny an observation",async()=>{
    const explicit={request:{...request.request,consentMode:"explicit",status:"pending_consent"}};
    const {calls}=await openSessions({
      "GET /me/sessions":{body:{sessions:[session("s1",{protocol:"rdp"})],next:""}},
      "GET /me/sessions?limit=100&status=active":{body:{sessions:[session("s1",{protocol:"rdp"})],next:""}},
      "GET /sessions/s1/shadow-requests":{body:explicit},
      [`POST /sessions/s1/shadow-requests/${requestId}/decision`]:{body:{changed:true}},
    });
    expect(await screen.findByText("Une observation en lecture seule est demandée. Elle ne commencera qu'après votre accord explicite.")).toBeTruthy();
    expect(screen.getByRole("button",{name:"Autoriser l'observation"})).toBeTruthy();
    expect(screen.getByRole("button",{name:"Refuser"})).toBeTruthy();
    fireEvent.click(screen.getByRole("button",{name:"Autoriser l'observation"}));
    expect(await screen.findByText("Vous avez autorisé cette observation en lecture seule. Elle peut maintenant commencer.")).toBeTruthy();
    const decision=calls.find(c=>c.method==="POST"&&c.path===`/sessions/s1/shadow-requests/${requestId}/decision`);
    expect(JSON.parse(String(decision?.body))).toEqual({decision:"approve"});
  });

  it("records an explicit refusal without creating an observation",async()=>{
    const explicit={request:{...request.request,consentMode:"explicit",status:"pending_consent"}};
    const {calls}=await openSessions({
      "GET /me/sessions":{body:{sessions:[session("s1",{protocol:"rdp"})],next:""}},
      "GET /me/sessions?limit=100&status=active":{body:{sessions:[session("s1",{protocol:"rdp"})],next:""}},
      "GET /sessions/s1/shadow-requests":{body:explicit},
      [`POST /sessions/s1/shadow-requests/${requestId}/decision`]:{body:{changed:true}},
    });
    await screen.findByText("Une observation en lecture seule est demandée. Elle ne commencera qu'après votre accord explicite.");
    fireEvent.click(screen.getByRole("button",{name:"Refuser"}));
    expect(await screen.findByText("Vous avez refusé cette demande d'observation. Aucun écran n'a été partagé.")).toBeTruthy();
    const decision=calls.find(c=>c.method==="POST"&&c.path===`/sessions/s1/shadow-requests/${requestId}/decision`);
    expect(JSON.parse(String(decision?.body))).toEqual({decision:"reject"});
  });
});
