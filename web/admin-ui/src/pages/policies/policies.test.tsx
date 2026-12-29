import { describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { fakeApi } from "../../test-helpers";
import { Policies } from "./Policies";
import { conditionsOf, noConditions, readRoleNames, validExplanation, validPolicyPage, validSimulation, withdrawalRefusals } from "./policyData";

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
    expect(form.textContent).toContain("on la retire, puis on en crée une autre");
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

  // ADR-0232: the proof goes with the policy the server was asked for, and the form is kept until it is created.
  it("asks for the second factor of an authorization, and sends it with the same policy", async () => {
    const challenge = { challenge: "ch-1", expiresIn: 120, factors: ["totp"] };
    const { calls, routes } = mount({ "POST /policies": { status: 428, body: challenge } });
    const form = await creation();
    fill(form, "allow");
    fireEvent.submit(form);
    let dialog = await screen.findByRole("dialog", { name: "Créer cut" });
    expect(within(dialog).getAllByRole("definition").map((d) => d.textContent)).toEqual(["autoriser", "dba", "vault:account:acc_1", "session:create"]);
    const code = within(dialog).getByLabelText(/Code de vérification/);
    expect(document.activeElement).toBe(code);
    expect(screen.queryByRole("form", { name: "Créer une politique" })).toBeNull(); // out of reach behind the window
    type(form, "Rôle", "everyone"); // were it reached, the proof still goes with what was asked
    routes["POST /policies"] = { status: 403, body: "second_factor_refused" };
    fireEvent.change(code, { target: { value: "000000" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Vérifier et continuer" }));
    await screen.findByText("Second facteur refusé. Recommencez.");
    expect(screen.queryByRole("dialog")).toBeNull();
    type(form, "Rôle", "dba");
    routes["POST /policies"] = { status: 428, body: { ...challenge, challenge: "ch-2" } };
    fireEvent.submit(form);
    dialog = await screen.findByRole("dialog", { name: "Créer cut" });
    routes["POST /policies"] = { status: 201, body: {} };
    fireEvent.change(within(dialog).getByLabelText(/Code de vérification/), { target: { value: "123456" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Vérifier et continuer" }));
    await screen.findByText(/cut.*créée/);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect((within(form).getByLabelText("Nom") as HTMLInputElement).value).toBe("");
    const asked = { ...candidate, effect: "allow" };
    expect(posts(calls).map((c) => c.body)).toEqual([
      asked, { ...asked, proof: { challenge: "ch-1", factor: "totp", code: "000000" } }, asked, { ...asked, proof: { challenge: "ch-2", factor: "totp", code: "123456" } },
    ]);
  });

  it("sends no proof once cancelled or expired, and says in words what the second factor refuses", async () => {
    const { calls, routes } = mount({ "POST /policies": { status: 428, body: { challenge: "ch-1", expiresIn: 0, factors: ["totp"] } } });
    const form = await creation();
    fill(form, "allow");
    fireEvent.submit(form);
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Annuler" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.submit(form);
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText(/Code de vérification/), { target: { value: "123456" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Vérifier et continuer" }));
    await screen.findByText(/a expiré/);
    expect(posts(calls)).toHaveLength(2);
    for (const [status, body, says] of [
      [403, "second_factor_not_enrolled", "votre compte n'en a pas"], [429, "second_factor_locked", "Trop de seconds facteurs refusés"], [429, "too many", "Trop de demandes"], [428, "{}", "que cette page ne sait pas présenter"],
    ] as const) {
      routes["POST /policies"] = { status, body };
      fireEvent.submit(form);
      await screen.findByText((text) => text.includes(says));
      expect((within(form).getByLabelText("Nom") as HTMLInputElement).value).toBe("cut");
    }
  });

  it("sends one request at a time, says how long to wait, and stays open while the proof is checked", async () => {
    let answer: (r: Response) => void = () => {};
    const sent: unknown[] = [];
    show(new Api(async (input, init) => {
      if (init?.method !== "POST") return new Response(JSON.stringify(page));
      expect(String(input)).toMatch(/\/policies$/);
      sent.push(JSON.parse(String(init.body)));
      return new Promise<Response>((resolve) => { answer = resolve; });
    }), ["policies.read", "policies.create"]);
    const challenge = JSON.stringify({ challenge: "ch-1", expiresIn: 120, factors: ["totp"] });
    const form = await creation();
    fill(form, "allow");
    fireEvent.submit(form);
    fireEvent.submit(form);
    expect(sent).toHaveLength(1);
    answer(new Response(challenge, { status: 428 }));
    fireEvent.keyDown(await screen.findByRole("dialog"), { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.submit(form);
    answer(new Response(challenge, { status: 428 }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText(/Code de vérification/), { target: { value: "123456" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Vérifier et continuer" }));
    await waitFor(() => expect(dialog.getAttribute("aria-busy")).toBe("true"));
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(screen.getByRole("dialog")).toBe(dialog);
    answer(new Response("second_factor_locked", { status: 429, headers: { "Retry-After": "40" } }));
    await screen.findByText("Trop de seconds facteurs refusés. Réessayez dans 40 s.");
    expect(sent).toHaveLength(3);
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

describe("a policy withdrawn (ADR-0231)", () => {
  const rights = ["policies.read", "policies.withdraw"];
  const reason = "the incident is over";
  const challenge = { challenge: "ch-1", expiresIn: 120, factors: ["totp"] };
  const back = { overlaps: { sameRole: { policies: [open], total: 1 }, otherRoles: none }, questions: [] };
  const wide = { "POST /policies/simulate": { body: back } };
  const pick = async (name: string) => {
    fireEvent.click(await screen.findByRole("button", { name: `Retirer la politique ${name}` }));
    return screen.findByRole("dialog");
  };
  const confirm = (dialog: HTMLElement, why = reason) => {
    fireEvent.change(within(dialog).getByLabelText(/^Motif/), { target: { value: why } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Retirer la politique" }));
  };
  const reads = (calls: { method: string }[]) => calls.filter((c) => c.method === "GET");

  it("withdraws an authorization with its reason, and reads the list again", async () => {
    const { calls } = mount({ ...wide, "POST /policies/policy_1/withdraw": { body: open } }, rights);
    const dialog = await pick("dba-open");
    await within(dialog).findByText(/Rien n'est encore retiré/);
    expect(dialog.textContent).toContain("prend l'accès");
    expect(dialog.textContent).not.toContain("Retirer ce refus");
    confirm(dialog, `  ${reason} `);
    expect((await screen.findByText("Politique dba-open retirée.")).textContent).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(reads(calls)).toHaveLength(2));
    expect(posts(calls)).toEqual([{ path: "/policies/simulate", body: { withdraw: "policy_1", questions: [] } }, { path: "/policies/policy_1/withdraw", body: { reason } }]);
  });

  it("asks for the second factor of a denial, and sends it with the same reason", async () => {
    const { calls, routes } = mount({ ...wide, "POST /policies/policy_2/withdraw": { status: 428, body: challenge } }, rights);
    const dialog = await pick("freeze-42");
    expect(dialog.textContent).toContain("rend l'accès");
    expect(within(dialog).getAllByRole("definition").map((d) => d.textContent)).toEqual(["refuser", "dba", "vault:account:*", "session:create"]);
    const focusedAsShown: boolean[] = [];
    const shown = new MutationObserver(() => {
      const field = within(dialog).queryByLabelText(/Code de vérification/);
      if (field) focusedAsShown.push(document.activeElement === field);
    });
    shown.observe(dialog, { childList: true, subtree: true });
    confirm(dialog);
    const code = await within(dialog).findByLabelText(/Code de vérification/);
    shown.disconnect();
    expect(focusedAsShown[0]).toBe(true);
    expect(document.activeElement).toBe(code);
    expect(dialog.textContent).toContain("Ce retrait rend un accès");
    routes["POST /policies/policy_2/withdraw"] = { status: 403, body: "second_factor_refused" };
    fireEvent.change(code, { target: { value: "000000" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Vérifier et continuer" }));
    expect((await within(dialog).findByText("Second facteur refusé. Recommencez."))).toBeTruthy();
    expect((within(dialog).getByLabelText(/^Motif/) as HTMLInputElement).value).toBe(reason);
    routes["POST /policies/policy_2/withdraw"] = { status: 428, body: challenge };
    confirm(dialog);
    fireEvent.change(await within(dialog).findByLabelText(/Code de vérification/), { target: { value: "123456" } });
    routes["POST /policies/policy_2/withdraw"] = { body: freeze };
    fireEvent.click(within(dialog).getByRole("button", { name: "Vérifier et continuer" }));
    await screen.findByText("Politique freeze-42 retirée.");
    expect(posts(calls).slice(1).map((c) => c.body)).toEqual([
      { reason }, { reason, proof: { challenge: "ch-1", factor: "totp", code: "000000" } }, { reason }, { reason, proof: { challenge: "ch-1", factor: "totp", code: "123456" } },
    ]);
  });

  it("does not send a proof after its challenge has expired", async () => {
    const { calls } = mount({ ...wide, "POST /policies/policy_2/withdraw": { status: 428, body: { ...challenge, expiresIn: 0 } } }, rights);
    const dialog = await pick("freeze-42");
    confirm(dialog);
    fireEvent.change(await within(dialog).findByLabelText(/Code de vérification/), { target: { value: "123456" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Vérifier et continuer" }));
    await within(dialog).findByText(/a expiré/);
    expect(posts(calls)).toHaveLength(2);
  });

  it("tries an exact policy on itself, and another on what is typed", async () => {
    const exact = { ...freeze, resourcePattern: "vault:account:acc_1" };
    const { calls, routes } = mount({ "GET /policies": { body: { ...page, items: [open, exact] } }, "POST /policies/simulate": { body: { ...trial, redundant: open } } }, rights);
    let dialog = await pick("freeze-42");
    const result = await within(dialog).findByRole("region", { name: "Résultat de l'essai" });
    expect(result.textContent).toMatch(/avant autorisé après refusé par une politique/);
    expect(result.textContent).toContain("le retrait ne changera rien");
    expect(within(dialog).queryByRole("form", { name: "Vérifier cet accès" })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Annuler" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    routes["POST /policies/simulate"] = { body: back };
    dialog = await pick("dba-open");
    await within(dialog).findByText(/Aucun accès précis vérifié/);
    routes["POST /policies/simulate"] = { body: trial };
    const form = within(dialog).getByRole("form", { name: "Vérifier cet accès" });
    fireEvent.change(within(form).getByLabelText(/Ressource à vérifier/), { target: { value: " vault:account:acc_9 " } });
    fireEvent.submit(form);
    await within(dialog).findByText(/session:create sur vault:account:acc_9/);
    expect(posts(calls).map((c) => c.body)).toEqual([
      { withdraw: "policy_2", questions: [{ roles: ["dba"], resource: "vault:account:acc_1", action: "session:create" }] },
      { withdraw: "policy_1", questions: [] },
      { withdraw: "policy_1", questions: [{ roles: ["dba"], resource: "vault:account:acc_9", action: "session:create" }] },
    ]);
    expect(reads(calls)).toHaveLength(1); // nothing was withdrawn: the list stands
  });

  it("says in words why the trial or the server refuses, and how long to wait", async () => {
    mount({ "POST /policies/simulate": { body: { ...back, refusal: "locks_author_out" } } }, rights);
    expect((await within(await pick("dba-open")).findByText(/votre propre droit de créer ou de retirer/)).textContent).toContain("Retrait refusé");
    cleanup();
    for (const [status, body, says, wait] of [
      [403, "forbidden", "il faut le droit de retirer", ""], [409, "locks_author_out", "votre propre droit", ""], [403, "second_factor_unavailable", "cette installation n'en a pas", ""],
      [403, "second_factor_not_enrolled", "votre compte n'en a pas", ""], [400, "the reason must be longer", "Refusé : 400 — the reason must be longer", ""],
      [429, "second_factor_locked", "seconds facteurs refusés. Réessayez dans 40 s.", "40"], [429, "too many", "Trop de demandes. Réessayez dans 7 s.", "7"], [428, "{}", "que cette page ne sait pas présenter", ""],
    ] as const) {
      show(new Api(async (input, init) => init?.method !== "POST" ? new Response(JSON.stringify(page))
        : String(input).endsWith("/simulate") ? new Response(JSON.stringify(back)) : new Response(body, { status, headers: wait ? { "Retry-After": wait } : {} })), rights);
      const dialog = await pick("dba-open");
      confirm(dialog);
      expect((await within(dialog).findByRole("alert")).textContent).toContain(says);
      expect((within(dialog).getByLabelText(/^Motif/) as HTMLInputElement).value).toBe(reason);
      cleanup();
    }
  });

  it("offers only to read the list again when the policy is gone, or may be", async () => {
    for (const [answer, says] of [[{ status: 404, body: "no_such_policy" }, "n'est plus en vigueur"], [{ status: 503, body: "upstream unavailable" }, "n'a pas confirmé"], [{ body: freeze }, "n'a pas confirmé"]] as const) {
      const { calls } = mount({ ...wide, "POST /policies/policy_1/withdraw": answer }, rights);
      const dialog = await pick("dba-open");
      confirm(dialog);
      expect((await within(dialog).findByRole("alert")).textContent).toContain(says);
      expect(within(dialog).queryByLabelText(/^Motif/)).toBeNull();
      fireEvent.click(within(dialog).getByText("Fermer", { selector: "button" }));
      await waitFor(() => expect(reads(calls)).toHaveLength(2));
      expect(screen.queryByText(/retirée\./)).toBeNull();
      cleanup();
    }
  });

  it("goes back a page when the last policy of a page leaves it", async () => {
    const { calls, routes } = mount({ ...wide, "GET /policies": { body: { ...page, totalItems: 51 } }, "GET /policies?page=2": { body: { ...page, page: 2, totalItems: 51, items: [open] } }, "POST /policies/policy_1/withdraw": { body: open } }, rights);
    await screen.findByRole("table");
    fireEvent.click(screen.getByRole("button", { name: "Suivant" }));
    await waitFor(() => expect(within(screen.getByRole("table")).getAllByRole("row")).toHaveLength(2));
    routes["GET /policies"] = { body: page };
    confirm(await pick("dba-open"));
    await waitFor(() => expect(reads(calls).map((c) => (c as { path?: string }).path)).toEqual(["/policies?page=1", "/policies?page=2", "/policies?page=1"]));
  });

  it("greys the button without the right, and wants a reason before anything leaves", async () => {
    mount({}, ["policies.read", "policies.create"]);
    expect(((await screen.findByRole("button", { name: "Retirer la politique dba-open" })) as HTMLButtonElement).getAttribute("data-capability-missing")).toBe("policies.withdraw");
    cleanup();
    const { calls } = mount(wide, rights);
    const dialog = await pick("dba-open");
    confirm(dialog, "too short");
    fireEvent.submit(within(dialog).getByRole("form", { name: "Retirer dba-open" }));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(posts(calls).map((c) => c.path)).toEqual(["/policies/simulate"]);
  });

  it("shows nothing of a trial of another shape", async () => {
    mount({ "POST /policies/simulate": { body: { ...back, refusal: "already_exists" } } }, rights);
    const dialog = await pick("dba-open");
    expect((await within(dialog).findByText(/forme inattendue/))).toBeTruthy();
    expect(within(dialog).queryByRole("region")).toBeNull();
    expect(validSimulation({ ...back, refusal: "not_found" }, 0, withdrawalRefusals)).toBe(true);
    expect(validSimulation({ ...back, refusal: "not_found" }, 0)).toBe(false);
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

describe("the conditions of a policy (ADR-0236)", () => {
  const office = { time: { days: ["mon", "fri"], from: "08:00", to: "18:00", timeZone: "Europe/Paris" }, networks: ["10.0.0.0/8"], secondFactor: "required" };
  const night = { time: { days: ["sun"], from: "22:00", to: "06:00", timeZone: "UTC" } };

  it("says in the list what each authorization asks for, in full", async () => {
    mount({ "GET /policies": { body: { ...page, totalItems: 3, items: [{ ...open, conditions: office }, { ...open, id: "p3", conditions: night }, { ...open, id: "p4", conditions: { unreadable: true } }] } } });
    const rows = within(await screen.findByRole("table")).getAllByRole("row").map((row) => row.textContent);
    expect(rows[1]).toContain("lun., ven. de 08:00 à 18:00 (Europe/Paris)");
    expect(rows[1]).toContain("depuis 10.0.0.0/8");
    expect(rows[1]).toContain("second facteur exigé");
    expect(rows[2]).toContain("dim. de 22:00 à 06:00 le lendemain (UTC)");
    expect(rows[3]).toContain("n'autorise rien ici");
  });

  it("shows no policy whose conditions it does not know", () => {
    for (const conditions of [{}, null, { country: "FR" }, { unreadable: false }, { time: { ...office.time, days: ["lundi"] } }, { time: { ...office.time, days: [] } }, { networks: [] }, { secondFactor: "optional" }]) {
      expect(validPolicyPage({ ...page, items: [{ ...open, conditions }] }, 1), JSON.stringify(conditions)).toBe(false);
    }
  });

  it("creates them, and shows them where the second factor is asked", async () => {
    const { calls, routes } = mount({ "POST /policies": { status: 428, body: { challenge: "ch-1", expiresIn: 120, factors: ["totp"] } } });
    const form = await creation();
    fill(form, "allow");
    fireEvent.click(within(form).getByLabelText("Limiter à un horaire"));
    fireEvent.click(within(form).getByLabelText("mer."));
    type(form, "Fuseau horaire", " Europe/Paris ");
    type(form, "À", "00:00");
    type(form, "Réseaux autorisés", "10.0.0.0/8, 192.0.2.4");
    fireEvent.click(within(form).getByLabelText("Exiger un second facteur"));
    fireEvent.submit(form);
    const dialog = await screen.findByRole("dialog", { name: "Créer cut" });
    expect(within(dialog).getAllByRole("definition").at(-1)!.textContent).toBe("lun., mar., jeu., ven. de 08:00 à 24:00 (Europe/Paris)depuis 10.0.0.0/8, 192.0.2.4second facteur exigé");
    routes["POST /policies"] = { status: 201, body: {} };
    fireEvent.change(within(dialog).getByLabelText(/Code de vérification/), { target: { value: "123456" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Vérifier et continuer" }));
    await screen.findByText(/cut.*créée/);
    const asked = { ...candidate, effect: "allow", conditions: { time: { days: ["mon", "tue", "thu", "fri"], from: "08:00", to: "24:00", timeZone: "Europe/Paris" }, networks: ["10.0.0.0/8", "192.0.2.4"], secondFactor: "required" } };
    expect(posts(calls).map((c) => c.body)).toEqual([asked, { ...asked, proof: { challenge: "ch-1", factor: "totp", code: "123456" } }]);
    // The next policy starts without them.
    expect((within(form).getByLabelText("Exiger un second facteur") as HTMLInputElement).checked).toBe(false);
    expect(within(form).queryByLabelText("Fuseau horaire")).toBeNull();
  });

  it("never leaves out a condition that the policy cannot have", async () => {
    const { calls } = mount();
    const form = await creation();
    fill(form);
    fireEvent.click(within(form).getByLabelText("Exiger un second facteur"));
    fireEvent.submit(form);
    expect((await within(form).findByRole("alert")).textContent).toContain("Seule une autorisation");
    type(form, "Effet", "allow");
    type(form, "Motif d’action", "session:*");
    click(form, "Essayer sans créer");
    expect((await within(form).findByRole("alert")).textContent).toContain("Seule une autorisation");
    type(form, "Motif d’action", "session:breakglass");
    fireEvent.click(within(form).getByLabelText("Limiter à un horaire"));
    for (const day of ["lun.", "mar.", "mer.", "jeu.", "ven."]) fireEvent.click(within(form).getByLabelText(day));
    fireEvent.submit(form);
    expect((await within(form).findByRole("alert")).textContent).toContain("au moins un jour");
    expect(posts(calls)).toEqual([]);
  });

  it("asks what the policies answer to a supposed request, and says what is missing", async () => {
    const { calls, routes } = mount({ "POST /policies/explain": { body: { allowed: false, outcome: "conditions_not_met", unmet: ["time", "network"], roles: ["dba"], policies: [{ policy: { ...open, conditions: office }, part: "unmet", unmet: ["time", "network"] }], totalPolicies: 1 } } });
    const form = await why();
    type(form, "Rôles", "dba");
    type(form, "Ressource exacte", "vault:account:acc_1");
    type(form, "Date et heure", "2026-12-28T20:00");
    type(form, "Adresse d'origine", " 192.0.2.4 ");
    fireEvent.click(within(form).getByLabelText("Second facteur présenté à la connexion"));
    click(form, "Expliquer");
    await within(form).findByText("Il manque : horaire, réseau.");
    const row = within(within(form).getByRole("table")).getAllByRole("row")[1];
    expect(row.textContent).toContain("conditions non remplieshoraire, réseau");
    expect(posts(calls)[0].body).toEqual({ roles: ["dba"], resource: "vault:account:acc_1", action: "session:create", context: { at: new Date("2026-12-28T20:00").toISOString(), sourceAddress: "192.0.2.4", secondFactor: true } });
    routes["POST /policies/explain"] = { body: { allowed: true, outcome: "allowed", allowedUntil: "2026-12-28T17:00:00Z", roles: ["dba"], policies: [], totalPolicies: 0 } };
    type(form, "Date et heure", "");
    expect(within(form).queryByRole("table")).toBeNull();
    click(form, "Expliquer");
    await within(form).findByText(/Cet accès est ouvert jusqu'au 28\/12\/2026/);
  });

  it("tries the policy with the supposed request", async () => {
    const { calls } = mount({ "POST /policies/simulate": { body: { ...trial, refusal: "invalid_conditions", questions: [{ before: { allowed: false, outcome: "no_policy" }, after: { allowed: false, outcome: "conditions_not_met" } }] } } });
    const form = await creation();
    fill(form, "allow");
    type(form, "Réseaux autorisés", "10.0.0.0/8");
    type(form, "Adresse d'origine", "192.0.2.4");
    click(form, "Essayer sans créer");
    const result = await screen.findByRole("region", { name: "Résultat de l'essai" });
    expect(result.textContent).toMatch(/après conditions non remplies/);
    expect(within(result).getByRole("alert").textContent).toContain("une condition n'est pas valide");
    expect(posts(calls)[0].body).toMatchObject({ policy: { conditions: { networks: ["10.0.0.0/8"] } }, context: { sourceAddress: "192.0.2.4" } });
  });

  it("believes no answer that contradicts itself about them", () => {
    const answer = { allowed: false, outcome: "conditions_not_met", unmet: ["time"], roles: [], policies: [], totalPolicies: 0 };
    expect(validExplanation(answer, false)).toBe(true);
    // Written by a later version of the server: it closes the access, and must not hide the rest.
    expect(validExplanation({ ...answer, unmet: ["unknown"], policies: [{ policy: { ...open, conditions: { unreadable: true } }, part: "unmet", unmet: ["unknown"] }], totalPolicies: 1 }, false)).toBe(true);
    for (const change of [{ unmet: undefined }, { unmet: [] }, { unmet: ["country"] }, { allowed: true, outcome: "allowed" }, { allowedUntil: "2026-12-28T17:00:00Z" }, { policies: [{ policy: open, part: "unmet", unmet: ["x"] }], totalPolicies: 1 }]) {
      expect(validExplanation({ ...answer, ...change }, false), JSON.stringify(change)).toBe(false);
    }
    expect(validExplanation({ ...answer, allowed: true, outcome: "allowed", unmet: undefined, allowedUntil: "soon" }, false)).toBe(false);
  });

  it("sends no condition that was not asked for", () => {
    expect(conditionsOf(noConditions())).toBeUndefined();
    expect(conditionsOf({ ...noConditions(), networks: " , " })).toBeUndefined();
  });
});
