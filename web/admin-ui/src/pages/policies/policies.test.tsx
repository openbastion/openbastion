import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { fakeApi } from "../../test-helpers";
import { Policies } from "./Policies";
import { readRoleNames, validExplanation, validPolicyPage, validSimulation } from "./policyData";

const open = { id: "policy_1", name: "dba-open", role: "dba", resourcePattern: "vault:account:*", actionPattern: "session:create", effect: "allow", createdBy: "admin", createdAt: "2026-12-24T10:00:00Z" };
const freeze = { ...open, id: "policy_2", name: "freeze-42", effect: "deny" };
const page = { page: 1, pageSize: 50, totalItems: 2, items: [open, freeze] };
const alice = { id: "user_a", username: "alice", displayName: "Alice", identitySource: "local", roles: ["dba"], state: "active", revision: "r1" };
const users = { page: 1, pageSize: 50, totalItems: 1, items: [alice] };
const denied = { allowed: false, outcome: "denied_by_policy", roles: ["dba"], policies: [{ policy: freeze, part: "decides" }, { policy: open, part: "overridden" }], totalPolicies: 2 };
const none = { policies: [], total: 0 };
const trial = {
  overlaps: { sameRole: { policies: [open], total: 1 }, otherRoles: none },
  questions: [{ before: { allowed: true, outcome: "allowed" }, after: { allowed: false, outcome: "denied_by_policy" } }],
};

type Routes = Parameters<typeof fakeApi>[0];

function show(api: Api, granted: string[], status: "ready" | "unavailable" = "ready") {
  render(
    <SignedInContext.Provider value={{ api, who: { sub: "user_1", username: "admin", roles: ["ops"], exp: 9999999999 }, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom(status, Object.fromEntries(granted.map((name) => [name, true])))}><Policies /></CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
}

function mount(routes: Routes = {}, granted = ["policies.read", "policies.create", "users.read"]) {
  const all: Routes = { "GET /policies": { body: page }, "POST /policies/explain": { body: denied }, "POST /policies/simulate": { body: trial }, "POST /policies": { status: 201, body: {} }, ...routes };
  const { api, calls } = fakeApi(all);
  show(api, granted);
  return { calls, routes: all };
}

const why = () => screen.findByRole("form", { name: "Pourquoi cet accès ?" });
const creation = () => screen.findByRole("form", { name: "Créer une politique" });
const type = (form: HTMLElement, label: string, value: string) => fireEvent.change(within(form).getByLabelText(label), { target: { value } });
const click = (form: HTMLElement, name: string) => fireEvent.click(within(form).getByRole("button", { name }));
const posts = (calls: { method: string; path: string; body?: unknown }[]) => calls.filter((c) => c.method === "POST").map((c) => ({ path: c.path, body: c.body }));

function fill(form: HTMLElement, effect = "deny") {
  type(form, "Nom", "cut");
  type(form, "Rôle", "dba");
  type(form, "Motif de ressource", "vault:account:acc_1");
  type(form, "Motif d’action", "session:create");
  type(form, "Effet", effect);
}
const candidate = { name: "cut", role: "dba", resourcePattern: "vault:account:acc_1", actionPattern: "session:create", effect: "deny" };

describe("the policies in force (ADR-0225)", () => {
  it("lists them, and pages with the filters of the page shown", async () => {
    const { calls } = mount({ "GET /policies": { body: { ...page, totalItems: 120 } }, "GET /policies?page=2&role=dba&effect=deny": { body: { ...page, page: 2, totalItems: 120 } } });
    const rows = within(await screen.findByRole("table")).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(rows[2].textContent).toContain("freeze-42");
    expect(rows[2].textContent).toContain("vault:account:*");
    expect(rows[2].textContent).toContain("refuser");
    expect(rows[2].textContent).toContain("créée par admin");
    const filters = screen.getByRole("form", { name: "Filtrer les politiques" });
    type(filters, "Rôle", " dba ");
    type(filters, "Effet", "deny");
    click(filters, "Filtrer");
    await waitFor(() => expect((screen.getByRole("button", { name: "Filtrer" }) as HTMLButtonElement).disabled).toBe(false));
    type(filters, "Rôle", "someone-else");
    fireEvent.click(screen.getByRole("button", { name: "Suivant" }));
    await waitFor(() => expect(calls).toHaveLength(3));
    expect(calls.map((c) => c.path)).toEqual(["/policies?page=1", "/policies?page=1&role=dba&effect=deny", "/policies?page=2&role=dba&effect=deny"]);
  });

  it("shows the refusal, and nothing of an answer of another shape", async () => {
    mount({ "GET /policies": { status: 503, body: "upstream unavailable" } });
    expect((await screen.findByRole("alert")).textContent).toContain("503 — upstream unavailable");
  });

  it("refuses an answer that is not a page of policies", async () => {
    mount({ "GET /policies": { body: { ...page, items: [{ ...open, effect: "maybe" }] } } });
    expect((await screen.findByRole("alert")).textContent).toContain("forme inattendue");
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("asks for nothing without the right to read, and still creates", async () => {
    const { calls } = mount({}, ["policies.create"]);
    const form = await creation();
    expect(screen.queryByRole("form", { name: "Pourquoi cet accès ?" })).toBeNull();
    expect((within(form).getByRole("button", { name: "Essayer sans créer" }) as HTMLButtonElement).disabled).toBe(true);
    expect(within(form).queryByLabelText("Ressource à vérifier")).toBeNull();
    fill(form, "allow");
    click(form, "Créer");
    expect((await screen.findByRole("status")).textContent).toContain("Politique cut créée");
    expect(calls.map((c) => c.path)).toEqual(["/policies"]);
  });

  it("only tries, without the right to create", async () => {
    const { calls } = mount({}, ["policies.read"]);
    const form = await screen.findByRole("form", { name: "Essayer sans créer" });
    expect(within(form).queryByRole("button", { name: "Créer" })).toBeNull();
    fill(form);
    fireEvent.submit(form);
    await screen.findByRole("region", { name: "Résultat de l'essai" });
    expect(posts(calls).map((c) => c.path)).toEqual(["/policies/simulate"]);
  });
});

describe("why this access (ADR-0225)", () => {
  it("explains for roles, the deciding policies first, and says what it leaves out", async () => {
    const { calls } = mount();
    const form = await why();
    type(form, "Rôles", "dba, ops ,dba");
    type(form, "Ressource exacte", " vault:account:acc_1 ");
    click(form, "Expliquer");
    await within(form).findByText("refusé par une politique");
    const rows = within(within(form).getByRole("table")).getAllByRole("row");
    expect(rows[1].textContent).toContain("donne la réponse");
    expect(rows[1].textContent).toContain("freeze-42");
    expect(rows[2].textContent).toContain("annulée par un refus");
    expect(form.textContent).toContain("ne veut pas dire que la session s'ouvrira");
    expect(posts(calls)).toEqual([{ path: "/policies/explain", body: { roles: ["dba", "ops"], resource: "vault:account:acc_1", action: "session:create" } }]);
    // The answer goes away with its question.
    type(form, "Ressource exacte", "vault:account:acc_2");
    expect(within(form).queryByRole("table")).toBeNull();
  });

  it("explains for a user found by the exact name, and warns that a disabled one does not get in", async () => {
    const { calls } = mount({
      "GET /directory/users/search?page=1&q=alice": { body: { ...users, totalItems: 2, items: [{ ...alice, id: "user_b", username: "alice2" }, alice] } },
      "POST /policies/explain": { body: { ...denied, allowed: true, outcome: "allowed", policies: [{ policy: open, part: "decides" }], totalPolicies: 130, userId: "user_a", userActive: false } },
    });
    const form = await why();
    type(form, "Question sur", "user");
    type(form, "Nom de connexion", "alice");
    type(form, "Ressource exacte", "vault:account:acc_1");
    click(form, "Expliquer");
    await within(form).findByText("autorisé");
    expect(form.textContent).toContain("ne peut pas se connecter");
    expect(form.textContent).toContain("1 politiques affichées sur 130");
    expect(posts(calls)[0].body).toEqual({ userId: "user_a", resource: "vault:account:acc_1", action: "session:create" });
  });

  it("does not guess a user from a close name", async () => {
    const { calls } = mount({ "GET /directory/users/search": { body: users } });
    const form = await why();
    type(form, "Question sur", "user");
    type(form, "Nom de connexion", "ali");
    type(form, "Ressource exacte", "r");
    click(form, "Expliquer");
    expect((await within(form).findByRole("alert")).textContent).toContain("Noms proches : alice");
    expect(posts(calls)).toEqual([]);
  });

  it("offers no question about a user without the right to read them, and shows a refusal", async () => {
    mount({ "POST /policies/explain": { status: 403, body: "access denied" } }, ["policies.read"]);
    const form = await why();
    expect(within(form).queryByLabelText("Question sur")).toBeNull();
    type(form, "Rôles", "dba");
    type(form, "Ressource exacte", "r");
    click(form, "Expliquer");
    expect((await within(form).findByRole("alert")).textContent).toContain("403 — access denied");
  });

  it("drops an answer that comes after its question changed", async () => {
    let answer: (r: Response) => void = () => {};
    const api = new Api((input) => (String(input).endsWith("/explain") ? new Promise<Response>((resolve) => { answer = resolve; }) : Promise.resolve(new Response(JSON.stringify(page)))));
    show(api, ["policies.read"]);
    const form = await why();
    type(form, "Rôles", "dba");
    type(form, "Ressource exacte", "r");
    click(form, "Expliquer");
    await within(form).findByRole("button", { name: "Lecture des politiques…" });
    type(form, "Rôles", "ops");
    answer(new Response(JSON.stringify(denied)));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(within(form).queryByRole("table")).toBeNull();
    expect((within(form).getByRole("button", { name: "Expliquer" }) as HTMLButtonElement).disabled).toBe(false);
  });
});

describe("a policy tried before it is created (ADR-0225)", () => {
  it("compares the answer before and after, warns about a denial, and creates nothing", async () => {
    const { calls } = mount();
    const form = await creation();
    expect(form.textContent).toContain("ne se retire pas");
    expect(form.textContent).not.toContain("coupe aussi les sessions");
    fill(form);
    expect(form.textContent).toContain("coupe aussi les sessions déjà ouvertes");
    click(form, "Essayer sans créer");
    const result = await screen.findByRole("region", { name: "Résultat de l'essai" });
    expect(result.textContent).toContain("Rien n'a été créé");
    expect(result.textContent).toMatch(/avant autorisé après refusé par une politique/);
    expect(within(result).getByRole("table").textContent).toContain("dba-open");
    expect(posts(calls)).toEqual([{ path: "/policies/simulate", body: { policy: candidate, questions: [{ roles: ["dba"], resource: "vault:account:acc_1", action: "session:create" }] } }]);
    // What was tried is not what the form says now.
    type(form, "Rôle", "ops");
    expect(screen.queryByRole("region", { name: "Résultat de l'essai" })).toBeNull();
  });

  it("asks about what was typed when the patterns are not exact, and about nothing otherwise", async () => {
    const { calls, routes } = mount({ "POST /policies/simulate": { body: { ...trial, questions: [] } } });
    const form = await creation();
    fill(form);
    type(form, "Motif de ressource", "vault:account:*");
    click(form, "Essayer sans créer");
    expect((await screen.findByRole("region", { name: "Résultat de l'essai" })).textContent).toContain("Aucun accès précis vérifié");
    routes["POST /policies/simulate"] = { body: trial };
    type(form, "Ressource à vérifier", "vault:account:acc_9");
    click(form, "Essayer sans créer");
    await screen.findByText(/session:create sur vault:account:acc_9/);
    expect(posts(calls).map((c) => (c.body as { questions: unknown[] }).questions)).toEqual([[], [{ roles: ["dba"], resource: "vault:account:acc_9", action: "session:create" }]]);
  });

  it("says why the creation would be refused, what is redundant, and what other roles resist", async () => {
    mount({ "POST /policies/simulate": { body: { refusal: "locks_author_out", redundant: freeze, overlaps: { sameRole: none, otherRoles: { policies: [{ ...open, role: "hr" }], total: 140 } }, questions: trial.questions } } });
    const form = await creation();
    fill(form);
    click(form, "Essayer sans créer");
    const result = await screen.findByRole("region", { name: "Résultat de l'essai" });
    expect(within(result).getByRole("alert").textContent).toContain("vous retirerait le droit");
    expect(result.textContent).not.toContain("Rien n'a été créé");
    expect(result.textContent).toContain("freeze-42 fait déjà tout");
    expect(result.textContent).toContain("pour d'autres rôles");
    expect(result.textContent).toContain("1 politiques affichées sur 140");
  });

  it("shows nothing of a trial or an explanation of another shape", async () => {
    mount({ "POST /policies/simulate": { body: { ...trial, refusal: "other" } }, "POST /policies/explain": { body: { ...denied, allowed: true } } });
    const form = await creation();
    fill(form);
    click(form, "Essayer sans créer");
    expect((await within(form).findByRole("alert")).textContent).toContain("forme inattendue");
    expect(screen.queryByRole("region", { name: "Résultat de l'essai" })).toBeNull();
    const question = await why();
    type(question, "Rôles", "dba");
    type(question, "Ressource exacte", "r");
    click(question, "Expliquer");
    expect((await within(question).findByRole("alert")).textContent).toContain("forme inattendue");
    expect(within(question).queryByRole("table")).toBeNull();
  });

  it("does not try an incomplete form", async () => {
    const { calls } = mount();
    const form = await creation();
    type(form, "Nom", "cut");
    click(form, "Essayer sans créer");
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(posts(calls)).toEqual([]);
  });

  it("creates what the form says, empties it, and reads the list again", async () => {
    const { calls } = mount();
    const form = await creation();
    fill(form);
    click(form, "Créer");
    await screen.findByText("Politique cut créée");
    await waitFor(() => expect(calls.filter((c) => c.method === "GET")).toHaveLength(2));
    expect(posts(calls)).toEqual([{ path: "/policies", body: candidate }]);
    expect((within(form).getByLabelText("Nom") as HTMLInputElement).value).toBe("");
  });

  it("keeps the form when the creation is refused", async () => {
    mount({ "POST /policies": { status: 409, body: "already exists" } });
    const form = await creation();
    fill(form);
    click(form, "Créer");
    expect((await within(form).findByRole("alert")).textContent).toContain("409 — already exists");
    expect((within(form).getByLabelText("Nom") as HTMLInputElement).value).toBe("cut");
  });
});

describe("what the screen takes from an answer", () => {
  it("refuses what is not whole or contradicts itself", () => {
    expect(validPolicyPage(page, 1)).toBe(true);
    for (const bad of [null, { ...page, page: 2 }, { ...page, totalItems: 1 }, { ...page, pageSize: 0 }, { ...page, items: [{ ...open, id: "" }] }, { ...page, items: [{ ...open, createdAt: "x" }] }]) expect(validPolicyPage(bad, 1)).toBe(false);
    expect(validExplanation(denied, false)).toBe(true);
    expect(validExplanation({ ...denied, userActive: true }, true)).toBe(true);
    for (const bad of [{ ...denied, allowed: true }, { ...denied, outcome: "maybe" }, { ...denied, totalPolicies: 1 }, { ...denied, userActive: true }, { ...denied, policies: [{ policy: open, part: "x" }] }]) expect(validExplanation(bad, false)).toBe(false);
    expect(validExplanation(denied, true)).toBe(false);
    expect(validSimulation(trial, 1)).toBe(true);
    for (const bad of [{ ...trial, refusal: "other" }, { ...trial, redundant: {} }, { ...trial, overlaps: { sameRole: none } }, { ...trial, overlaps: { sameRole: { policies: [open], total: 0 }, otherRoles: none } }, { ...trial, questions: [] }, { ...trial, questions: [{ before: trial.questions[0].before }] }]) expect(validSimulation(bad, 1)).toBe(false);
  });

  it("reads the roles typed, each once", () => expect(readRoleNames(" a, b ,,a")).toEqual(["a", "b"]));
});
