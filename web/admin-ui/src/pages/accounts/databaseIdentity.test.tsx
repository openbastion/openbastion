import { afterEach, describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { Accounts } from "./Accounts";
import { creatorScript } from "./creatorScript";

const signedIn = (api: Api) => {
  render(<SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}><Accounts /></SignedInContext.Provider>);
  fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 });
};
const page = (items: unknown[]) => ({ body: { items, page: 1, pageSize: 20, totalItems: items.length } });
const shared = { id: "acc_db", name: "boutique", username: "ob_creator", targetHost: "db:5432", protocol: "postgresql", rotationPolicy: "manual", createdAt: "2026-12-24T10:00:00Z", databaseName: "shop", databaseMode: "read_only", databaseIdentity: "shared" };
const perSession = { ...shared, databaseIdentity: "per_session", databaseProfile: "shop_read", stuckSessionAccounts: 2 };
const identity = "/vault/accounts/acc_db/database-identity", made = "/vault/accounts/acc_db/session-accounts";
const words = { read: "read", profile: "profile", rights: "rights", creator: "creator" };

afterEach(() => { Reflect.deleteProperty(navigator, "clipboard"); });

describe("ADR-0240 an account of the database for each session", () => {
  it("shows the script for the names given, and saves only once told it is for good", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([shared]), [`PUT ${identity}`]: { body: {} } });
    let copied = "";
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (text: string) => { copied = text; } } });
    signedIn(api);
    const open = await screen.findByRole("button", { name: "Un compte par session" });
    expect(screen.queryByRole("button", { name: "Comptes de session" })).toBeNull();
    fireEvent.click(open);
    const dialog = within(await screen.findByRole("dialog"));
    expect(dialog.queryByLabelText(/^Script/)).toBeNull();
    fireEvent.change(dialog.getByLabelText(/^Profil/), { target: { value: "shop_read" } });
    const script = (dialog.getByLabelText(/^Script/) as HTMLTextAreaElement).value;
    for (const part of ['CREATE ROLE "shop_read" NOLOGIN;', '-- GRANT CONNECT ON DATABASE "shop"', 'ALTER ROLE "ob_creator" NOSUPERUSER CREATEROLE', 'GRANT "shop_read" TO "ob_creator" WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;']) expect(script).toContain(part);
    fireEvent.click(dialog.getByRole("button", { name: "Copier le script" }));
    await dialog.findByText("Script copié.");
    expect(copied).toBe(script);
    const save = dialog.getByRole("button", { name: "Créer un compte par session" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    fireEvent.submit(dialog.getByRole("form"));
    fireEvent.click(dialog.getByLabelText(/ne redeviendra pas partagé/));
    expect(save.disabled).toBe(false);
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
    fireEvent.click(save);
    await screen.findByText("acc_db : chaque connexion aura son propre compte, avec les droits de shop_read");
    expect(calls.find((c) => c.method === "PUT")!.body).toEqual({ databaseIdentity: "per_session", databaseProfile: "shop_read" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it.each([
    ["the database account was refused (profile_can_log_in): the profile can log in", 409, /Le profil peut se connecter : passez-le en NOLOGIN/],
    ["the database account could not be asked", 409, /^409 — the database account could not be asked$/],
  ])("says what to correct: %s", async (body, status, said) => {
    const { api } = fakeApi({ "GET /vault/accounts": page([perSession]), [`PUT ${identity}`]: { status, body } });
    signedIn(api);
    fireEvent.click(await screen.findByRole("button", { name: "Changer le profil" }));
    const dialog = within(await screen.findByRole("dialog"));
    expect((dialog.getByLabelText(/^Profil/) as HTMLInputElement).value).toBe("shop_read");
    expect(dialog.queryByRole("checkbox")).toBeNull();
    fireEvent.click(dialog.getByRole("button", { name: "Changer le profil" }));
    expect(await dialog.findByText(said)).toBeTruthy();
  });

  it("lists the accounts made, with the name and the cause of those that remain", async () => {
    const one = { profile: "shop_read", sessionId: "ses_1", operatorId: "alice", sessionEndsAt: "2026-12-30T10:00:00Z", attempts: 4 };
    const answer: { body: unknown } = { body: { totalItems: 9, maxPendingRemovals: 1, items: [
      { ...one, role: "ob_stuck", state: "removing", removingSince: "2026-12-30T09:00:00Z", reason: "sessions_remain" },
      { ...one, role: "ob_live", state: "active", attempts: 0 },
    ] } };
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([perSession]), [`GET ${made}`]: answer });
    signedIn(api);
    expect(await screen.findByText("un compte par session · profil shop_read")).toBeTruthy();
    expect(screen.getByText("2 suppressions en échec")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Comptes de session" }));
    const dialog = within(await screen.findByRole("dialog"));
    const row = within((await dialog.findByText("ob_stuck")).closest("li")!);
    for (const text of ["suppression en échec", "Des connexions de ce compte ne se ferment pas.", "session ses_1 · opérateur alice", /profil shop_read$/, /essais : 4/]) expect(row.getByText(text)).toBeTruthy();
    const live = within(dialog.getByText("ob_live").closest("li")!);
    expect(live.getByText("en service")).toBeTruthy();
    expect(live.queryByText(/essais/)).toBeNull();
    expect(dialog.getByText(/aucune session ne s'ouvre avec ce compte/)).toBeTruthy();
    expect(dialog.getByText("2 comptes affichés sur 9.")).toBeTruthy();
    answer.body = { totalItems: 0, maxPendingRemovals: 1, items: [] };
    fireEvent.click(dialog.getByRole("button", { name: "Actualiser" }));
    expect(await dialog.findByText("Aucun compte de session sur cette base.")).toBeTruthy();
    const listed = calls.filter((c) => c.path === "/vault/accounts" || c.path.startsWith("/vault/accounts?")).length;
    fireEvent.click(dialog.getByRole("button", { name: "Fermer" }));
    await waitFor(() => expect(calls.filter((c) => c.path === "/vault/accounts" || c.path.startsWith("/vault/accounts?")).length).toBe(listed + 1));
  });

  it("says why the accounts made cannot be read", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([perSession]), [`GET ${made}`]: { status: 403, body: "denied" } });
    signedIn(api);
    fireEvent.click(await screen.findByRole("button", { name: "Comptes de session" }));
    expect(await screen.findByText("403 — denied")).toBeTruthy();
    expect(screen.queryByText("Aucun compte de session sur cette base.")).toBeNull();
  });

  it("is offered to PostgreSQL accounts only", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([{ ...shared, id: "acc_my", protocol: "mysql" }]) });
    signedIn(api);
    await screen.findByText("acc_my");
    expect(screen.queryByRole("button", { name: "Un compte par session" })).toBeNull();
  });

  it("quotes the names of the script, and writes none that would leave its line", () => {
    const names = { creator: 'a"; DROP ROLE x; --', profile: "p", database: "d" };
    expect(creatorScript(names, words)).toContain('ALTER ROLE "a""; DROP ROLE x; --" NOSUPERUSER');
    for (const profile of ["", "p\nDROP ROLE x;", "p\r", "p\u2028x", "p\u0000"]) expect(creatorScript({ ...names, profile }, words), JSON.stringify(profile)).toBeUndefined();
    expect(creatorScript({ ...names, database: "d\nDROP" }, words)).toBeUndefined();
  });
});
