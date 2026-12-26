import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { MySessions } from "./MySessions";
import { OnBehalfNote, requestOutcome, requesterText } from "./OnBehalf";
import { PendingRequests } from "./PendingRequests";
import { SessionRequest } from "./SessionRequest";
import type { Session } from "../../shared/api";

// Opening a session for somebody else from the request form (ADR-0207): who is offered, what is
// sent and on which route, what each refusal says, and what the lists show afterwards.

type Routes = Parameters<typeof fakeApi>[0];
const user = (id: string, displayName: string) => ({ id, username: id.replace("user_", ""), displayName, identitySource: "local", roles: ["ops"], state: "active", revision: "1" });
const people = (items: unknown[], totalItems = items.length) => ({ items, page: 1, pageSize: 50, totalItems });
const created: Session = {
  id: "sess_9", status: "active", protocol: "ssh", requestedBy: "user_admin", onBehalfOf: "user_dylan", privilegedAccountId: "acc_1",
  justification: "vendor visit", breakGlass: false, createdAt: "2026-12-24T08:00:00Z", expiresAt: "2030-01-01T00:00:00Z",
};
const all = { "sessions.create": true, "sessions.createOnBehalf": true, "sessions.breakglass": true, "users.read": true };

function form(routes: Routes = {}, granted: Record<string, boolean> = all, account: { id: string; protocol: string } | null = { id: "acc_1", protocol: "ssh" }) {
  const fake = fakeApi({
    "GET /me/accounts": { body: { truncated: false, accounts: [{ id: "acc_1", name: "db", protocol: "ssh", approvalRequired: false }] } },
    "GET /directory/users/search": { body: people([user("user_admin", "Ada"), user("user_dylan", "Dylan")]) },
    ...routes,
  });
  const onDone = vi.fn();
  const who = { sub: "user_admin", username: "admin", roles: ["ops"], exp: 9999999999 };
  render(
    <SignedInContext.Provider value={{ api: fake.api, who, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom("ready", granted)}>
        <SessionRequest onDone={onDone} initialAccount={account ?? undefined} />
      </CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
  const posts = () => fake.calls.filter((c) => c.method === "POST");
  const searches = () => fake.calls.filter((c) => c.path.startsWith("/directory"));
  return { onDone, posts, searches };
}
const field = (name: string | RegExp) => screen.getByLabelText(name) as HTMLInputElement;
const type = (name: string | RegExp, value: string) => fireEvent.change(field(name), { target: { value } });
const forSomebody = () => type("Session pour", "other");
const send = () => fireEvent.submit(screen.getByRole("form", { name: "Demander une session" }));
async function choose() {
  fireEvent.click(screen.getByRole("button", { name: "Chercher la personne" }));
  await screen.findByRole("option", { name: "Dylan (dylan)" });
  type("Personne", "user_dylan");
}
async function complete() {
  forSomebody();
  await choose();
  type("Justification", "  vendor\n visit  ");
  type(/^Ticket/, " CHG-1 ");
}

describe("the request form, for somebody else", () => {
  it("is offered only to who has the right, and keeps the ordinary request as it was", async () => {
    const { posts } = form({ "POST /sessions": { status: 201, body: created } }, { ...all, "sessions.createOnBehalf": false });
    expect(screen.queryByLabelText("Session pour")).toBeNull();
    type("Justification", "patch");
    send();
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0].path).toBe("/sessions");
    expect(Object.keys(posts()[0].body as object)).not.toContain("onBehalfOf");
  });

  it("sends the person, the reason and the ticket to the route of its own, and nothing else", async () => {
    const { posts, onDone } = form({ "POST /sessions/on-behalf": { status: 201, body: created } });
    expect(field("Session pour").value).toBe("self");
    expect(screen.getByLabelText("Demande Break-Glass (urgence)")).toBeTruthy();
    fireEvent.click(screen.getByLabelText("Demande Break-Glass (urgence)"));
    await complete();
    expect(screen.queryByLabelText("Demande Break-Glass (urgence)")).toBeNull();
    send();
    await waitFor(() => expect(onDone).toHaveBeenCalledWith(created));
    expect(posts()).toHaveLength(1);
    expect(posts()[0]).toMatchObject({ path: "/sessions/on-behalf" });
    expect(posts()[0].body).toEqual({ targetAccountId: "acc_1", protocol: "ssh", onBehalfOf: "user_dylan", justification: "vendor visit", ticket: "CHG-1", durationMinutes: 30 });
  });

  it("goes back to the ordinary route, without the person, when the choice changes back", async () => {
    const { posts } = form({ "POST /sessions": { status: 201, body: created } });
    await complete();
    type("Session pour", "self");
    send();
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0].path).toBe("/sessions");
    expect(JSON.stringify(posts()[0].body)).not.toContain("dylan");
  });

  it("does not say an account is closed to somebody else because it is closed to the caller (ADR-0236)", async () => {
    form({ "GET /me/accounts": { body: { truncated: false, accounts: [{ id: "acc_1", name: "db", protocol: "ssh", approvalRequired: false, unmet: ["time"] }] } } }, all, null);
    await waitFor(() => expect(document.body.textContent).toContain("pas ouvert maintenant"));
    forSomebody();
    expect(document.body.textContent).not.toContain("pas ouvert maintenant");
  });

  it("offers nothing but this to who cannot open their own session", () => {
    form({}, { ...all, "sessions.create": false });
    expect(screen.queryByLabelText("Session pour")).toBeNull();
    expect(screen.getByLabelText("Personne")).toBeTruthy();
  });

  it("sends nothing while the person, the reason or the ticket is missing", async () => {
    const { posts } = form();
    forSomebody();
    type("Justification", "too short");
    send();
    expect(await screen.findByText("Choisissez la personne qui utilisera la session.")).toBeTruthy();
    expect(screen.getByText("Une justification de 10 caractères à 256 octets est requise.")).toBeTruthy();
    expect(screen.getByText("Un ticket est obligatoire pour ouvrir une session pour une autre personne.")).toBeTruthy();
    await choose();
    type(/^Ticket/, "CHG-1");
    type("Justification", "é".repeat(129));
    send();
    expect(await screen.findByText("Une justification de 10 caractères à 256 octets est requise.")).toBeTruthy();
    expect(posts()).toHaveLength(0);
  });

  it("searches active people on demand, never the caller, and forgets the choice on a new search", async () => {
    const answer: { status?: number; body?: unknown } = { body: people([user("user_admin", "Ada"), user("user_dylan", "Dylan")], 80) };
    const { searches, posts } = form({ "GET /directory/users/search": answer });
    forSomebody();
    expect(searches()).toHaveLength(0);
    expect(field("Personne").disabled).toBe(true);
    type("Chercher une personne", " dyl ");
    // False: the key was taken, so the browser does not submit the form.
    expect(fireEvent.keyDown(field("Chercher une personne"), { key: "Enter" })).toBe(false);
    await screen.findByRole("option", { name: "Dylan (dylan)" });
    expect(searches().map((c) => c.path)).toEqual(["/directory/users/search?page=1&state=active&q=dyl"]);
    expect(screen.queryByRole("option", { name: /Ada/ })).toBeNull();
    expect(screen.getByText("D'autres comptes correspondent : précisez la recherche.")).toBeTruthy();
    type("Personne", "user_dylan");
    answer.status = 503;
    fireEvent.click(screen.getByRole("button", { name: "Chercher la personne" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(field("Personne").value).toBe("");
    expect(screen.queryByRole("option", { name: /Dylan/ })).toBeNull();
    Object.assign(answer, { status: 200, body: { items: [{ id: "user_x" }], page: 1, pageSize: 50, totalItems: 1 } });
    fireEvent.click(screen.getByRole("button", { name: "Chercher la personne" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByRole("option", { name: /user_x/ })).toBeNull();
    Object.assign(answer, { status: 200, body: people([user("user_admin", "Ada")]) });
    fireEvent.click(screen.getByRole("button", { name: "Chercher la personne" }));
    expect(await screen.findByText("Aucun autre compte actif ne correspond.")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    type("Justification", "vendor visit");
    type(/^Ticket/, "CHG-1");
    send();
    expect(await screen.findByText("Choisissez la personne qui utilisera la session.")).toBeTruthy();
    expect(posts()).toHaveLength(0);
  });

  it("takes a typed identifier from who may not search the directory, but not their own", async () => {
    const { searches, posts } = form({ "POST /sessions/on-behalf": { status: 201, body: created } }, { ...all, "users.read": false });
    forSomebody();
    type("Personne", " user_admin ");
    type("Justification", "vendor visit");
    type(/^Ticket/, "CHG-1");
    send();
    expect(await screen.findByText("Pour vous-même, choisissez « Moi ».")).toBeTruthy();
    expect(posts()).toHaveLength(0);
    // Changing the choice forgets the person and what was said of them.
    type("Session pour", "self");
    forSomebody();
    expect(field("Personne").value).toBe("");
    expect(screen.queryByText("Pour vous-même, choisissez « Moi ».")).toBeNull();
    type("Personne", " user_dylan ");
    send();
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0].body).toMatchObject({ onBehalfOf: "user_dylan" });
    expect(searches()).toHaveLength(0);
  });

  it.each([
    [403, "on_behalf_forbidden", /Vous n'avez pas le droit/],
    [403, "beneficiary_not_eligible", /ne peut pas ouvrir cette session elle-même/],
    [404, "account_not_found", /n'existe pas/],
    [409, "account_conflict", /vérifiez le protocole/],
    [409, "approver_is_initiator", /votre propre demande/],
    [409, "no_approver", /pas de supérieur déclaré/],
    [429, "too_many_pending", /attendent déjà/],
    [400, "invalid_request", /format du ticket/],
  ])("explains %s %s and keeps the fields", async (status, code, message) => {
    const { onDone } = form({ "POST /sessions/on-behalf": { status, body: { code, message: "server words" } } });
    await complete();
    send();
    expect((await screen.findByRole("alert")).textContent).toMatch(message);
    expect(screen.queryByText(/n'est pas confirmée/)).toBeNull();
    expect(field("Personne").value).toBe("user_dylan");
    expect(field(/^Ticket/).value).toBe(" CHG-1 ");
    expect(onDone).not.toHaveBeenCalled();
  });

  it("does not pretend to know the outcome of any other failure", async () => {
    form({ "POST /sessions/on-behalf": { status: 502, body: { code: "something_new" } } });
    await complete();
    send();
    expect((await screen.findByRole("alert")).textContent).toMatch(/n'est pas confirmée.*Avant de renvoyer/);
  });
});

describe("a session opened for somebody else, once recorded", () => {
  const t = ((key: string, values?: Record<string, unknown>) => `${key} ${values ? JSON.stringify(values) : ""}`) as never;
  const own = { ...created, onBehalfOf: undefined };

  it("is said to be for them, and who decides", () => {
    expect(requestOutcome(created, t)).toMatch(/^sessions.onBehalf.opened .*user_dylan/);
    expect(requestOutcome({ ...created, status: "pending_approval" }, t)).toMatch(/^sessions.onBehalf.pendingApproval .*user_dylan/);
    expect(requestOutcome({ ...created, status: "denied" }, t)).toMatch(/^sessions.request.status/);
    expect(requestOutcome(own, t)).toMatch(/^sessions.request.status/);
    expect(requestOutcome({ ...own, status: "pending_approval" }, t)).toMatch(/^sessions.request.pendingApproval/);
    expect(requesterText(created, t)).toMatch(/user_admin.*user_dylan/);
    expect(requesterText(own, t)).toBe("user_admin");
  });

  it("carries the badge from onBehalfOf alone", () => {
    const { container, unmount } = render(<OnBehalfNote session={own} />);
    expect(container.innerHTML).toBe("");
    unmount();
    render(<OnBehalfNote session={created} person={(id) => (id === "user_dylan" ? "Dylan" : id)} />);
    expect(screen.getByText("Ouverte par un administrateur").parentElement?.textContent).toContain("pour Dylan");
  });

  it("says so to the approver and to the person it is for", async () => {
    render(<PendingRequests pending={{ items: [{ ...created, status: "pending_approval" }], page: 1, pageSize: 20, totalItems: 1 }} currentUserId="user_bob" onApprove={vi.fn()} onReject={vi.fn()} />);
    expect(within(screen.getAllByRole("row")[1]).getByText("Ouverte par un administrateur").parentElement?.textContent).toContain("pour user_dylan");
    const { api } = fakeApi({ "GET /me/sessions": { body: { sessions: [created, { ...own, id: "sess_8" }], next: "" } } });
    render(
      <SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}><MySessions onOpen={vi.fn()} /></SignedInContext.Provider>,
    );
    const row = (await screen.findByText("sess_8")).closest("tr") as HTMLElement;
    expect(within(row).queryByText("Ouverte par un administrateur")).toBeNull();
    const theirs = screen.getAllByText("sess_9").map((e) => e.closest("tr") as HTMLElement).find((r) => within(r).queryByText(/par user_admin/));
    expect(theirs).toBeTruthy();
  });
});
