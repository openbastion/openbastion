import { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { findingsFor } from "../audit/posture";
import { accountMatchesFilterRule } from "../../shared/savedAccountViews";
import { Accounts } from "./Accounts";

const signedIn = (api: Api, node: ReactNode) => render(<SignedInContext.Provider value={{ api, who: { sub: "alice", username: "alice", roles: [], exp: 9999999999 }, signOut: () => {} }}>{node}</SignedInContext.Provider>);
const page = (items: unknown[]) => ({ body: { items, page: 1, pageSize: 20, totalItems: items.length } });
const account = { id: "acc_1", name: "web", username: "app", targetHost: "web:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-12-29T10:00:00Z", hostKeyFingerprint: "SHA256:k" };
const openAccounts = () => fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 });

afterEach(() => vi.restoreAllMocks());

describe("ADR-0127 a rotation whose outcome is unknown", () => {
  const unconfirmed = { ...account, rotationUnconfirmedSince: "2026-12-29T11:00:00Z" };

  it("is said to be unknown, never done nor failed", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([unconfirmed, { ...account, id: "acc_2", name: "db" }]) });
    signedIn(api, <Accounts />);
    openAccounts();
    const badges = await screen.findAllByText("résultat inconnu");
    expect(badges).toHaveLength(1);
    expect(badges[0].className).toContain("warn");
    expect(badges[0].getAttribute("title")).toMatch(/2026-12-29T11:00:00Z.*n'a pas confirmé/);
  });

  it("is a finding, and never passes for a healthy rotation", () => {
    const t = ((key: string) => key) as never;
    expect(findingsFor([unconfirmed], 0, t)[0].reasons).toEqual([{ text: "security.reasons.rotationUnconfirmed", rotation: true }]);
    const rule = (value: string) => ({ field: "rotation", comparison: "is", value }) as never;
    expect(accountMatchesFilterRule(unconfirmed, rule("failed"))).toBe(true);
    expect(accountMatchesFilterRule(unconfirmed, rule("none"))).toBe(false);
    expect(accountMatchesFilterRule(account, rule("none"))).toBe(true);
  });
});

describe("ADR-0127 the owner of an account", () => {
  const setup = (acc: object) => {
    const fake = fakeApi({ "GET /vault/accounts": page([acc]), "PUT /vault/accounts/acc_1/owner": { body: {} } });
    signedIn(fake.api, <Accounts />);
    openAccounts();
    return fake.calls;
  };
  const puts = (calls: { method: string }[]) => calls.filter((c) => c.method === "PUT");

  it("is shown, and changed by the question asked", async () => {
    vi.spyOn(window, "prompt").mockReturnValue("  Équipe bases ");
    const calls = setup({ ...account, owner: "Ann" });
    expect(await screen.findByText("Responsable : Ann")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Changer le responsable" }));
    expect(window.prompt).toHaveBeenCalledWith(expect.stringContaining("aucun droit"), "Ann");
    await waitFor(() => expect(puts(calls)).toMatchObject([{ path: "/vault/accounts/acc_1/owner", body: { owner: "Équipe bases" } }]));
  });

  it("is removed by an empty answer", async () => {
    vi.spyOn(window, "prompt").mockReturnValue("");
    const calls = setup({ ...account, owner: "Ann" });
    fireEvent.click(await screen.findByRole("button", { name: "Changer le responsable" }));
    await waitFor(() => expect(puts(calls)).toMatchObject([{ body: { owner: "" } }]));
  });

  it("is given at onboarding", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([]), "POST /vault/accounts": { status: 201 } });
    signedIn(api, <Accounts />);
    openAccounts();
    fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
    const field = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
    field("Identifiant", "acc_1"); field("Nom", "web"); field("Utilisateur sur la cible", "app"); field("Cible (hôte:port)", "web:22");
    field("Responsable (facultatif)", " Ann ");
    fireEvent.submit(screen.getByLabelText("Identifiant").closest("form")!);
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toMatchObject({ id: "acc_1", owner: "Ann" }));
  });

  it.each([["the question is dismissed", null], ["nothing changed", ""]])("sends nothing when %s", async (_, answer) => {
    vi.spyOn(window, "prompt").mockReturnValue(answer);
    const calls = setup(account);
    fireEvent.click(await screen.findByRole("button", { name: "Désigner un responsable" }));
    expect(window.prompt).toHaveBeenCalledOnce();
    await Promise.resolve();
    expect(puts(calls)).toEqual([]);
  });
});
