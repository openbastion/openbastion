import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { Accounts } from "./Accounts";

const list = "GET /vault/target-declarations";
const web = { namespace: "billing", name: "web", status: "proposed", digest: "d1", changedAt: "2026-12-29T10:00:00Z", protocol: "ssh", targetHost: "web:22", username: "ops", description: "<b>the shop</b>" };
const page = (items: unknown[], namespaces: unknown[] = [{ namespace: "billing", readAt: "2026-12-29T10:00:00Z" }]) => ({ body: { namespaces, items, page: 1, pageSize: 20, totalItems: items.length } });
const accounts = { body: { items: [], page: 1, pageSize: 20, totalItems: 0 } };

function open(routes: Parameters<typeof fakeApi>[0], view: "declarations" | "accounts" = "declarations") {
  const fake = fakeApi({ "GET /vault/accounts": accounts, ...routes });
  render(<SignedInContext.Provider value={{ api: fake.api, who: { sub: "ann", username: "ann", roles: [], exp: 9999999999 }, signOut: () => {} }}><Accounts initialView={view} /></SignedInContext.Provider>);
  return fake.calls;
}
const sent = (calls: { method: string; path: string; body?: unknown }[]) => calls.filter((c) => c.method === "POST").map(({ path, body }) => ({ path, body }));
const type = (label: RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("ADR-0242 targets declared in Kubernetes", () => {
  it("says who declared what, as text, and asks first for what waits for a decision", async () => {
    const calls = open({ [list]: page([web]) });
    expect(await screen.findByText("déclaré par l'espace « billing »")).toBeTruthy();
    expect(screen.getByText(/<b>the shop<\/b>/)).toBeTruthy();
    expect(screen.getByText("ssh · web:22")).toBeTruthy();
    expect(calls.find((c) => c.path.startsWith("/vault/target-declarations"))?.path).toContain("status=proposed%2Crefused");
    fireEvent.change(screen.getByLabelText("Afficher"), { target: { value: "all" } });
    await waitFor(() => expect(calls.filter((c) => c.path.startsWith("/vault/target-declarations")).at(-1)?.path).not.toContain("status"));
  });

  it("adopts what was read, under its digest, without saying the target again", async () => {
    const calls = open({ [list]: page([web]), "POST /vault/target-declarations/billing/web/adoption": { status: 201 } });
    fireEvent.click(await screen.findByRole("button", { name: "Adopter billing/web" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog.textContent).toContain("web:22");
    expect(within(dialog).queryByLabelText(/Cible|Protocole/)).toBeNull();
    type(/Clé d'hôte/, "ssh-ed25519 AAAA");
    type(/Secret initial/, "pw");
    fireEvent.submit(within(dialog).getByRole("form", { name: "Adopter" }));
    await waitFor(() => expect(sent(calls)).toEqual([{ path: "/vault/target-declarations/billing/web/adoption", body: {
      digest: "d1", id: "acc_billing_web", name: "billing/web", rotationPolicy: "manual", reconciliationAccountId: "", approvalRequired: false, hostKey: "ssh-ed25519 AAAA", initialSecret: btoa("pw") } }]));
    expect(await screen.findByText("Le compte acc_billing_web est créé à partir de la déclaration.")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("adopts with a certificate: no secret is sent", async () => {
    const calls = open({ [list]: page([web]), "POST /vault/target-declarations/billing/web/adoption": { status: 201 } });
    fireEvent.click(await screen.findByRole("button", { name: "Adopter billing/web" }));
    const dialog = await screen.findByRole("dialog");
    type(/Secret initial/, "typed first");
    fireEvent.change(within(dialog).getByLabelText(/Authentification|Ouverture/), { target: { value: "certificate" } });
    type(/Clé d'hôte/, "ssh-ed25519 AAAA");
    fireEvent.submit(within(dialog).getByRole("form", { name: "Adopter" }));
    await waitFor(() => expect(sent(calls)[0]?.body).toEqual({ digest: "d1", id: "acc_billing_web", name: "billing/web", rotationPolicy: "manual", approvalRequired: false, hostKey: "ssh-ed25519 AAAA", sshAuthentication: "certificate" }));
  });

  it("keeps the dialog and says why when it changed since, then reads again", async () => {
    const calls = open({ [list]: page([web]), "POST /vault/target-declarations/billing/web/adoption": { status: 409, body: "the declaration changed" } });
    fireEvent.click(await screen.findByRole("button", { name: "Adopter billing/web" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.submit(within(dialog).getByRole("form", { name: "Adopter" }));
    await waitFor(() => expect(dialog.textContent).toContain("the declaration changed"));
    const reads = () => calls.filter((c) => c.path.startsWith("/vault/target-declarations?")).length;
    const before = reads();
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(reads()).toBe(before + 1));
  });

  it("asks before setting aside, and keeps the refusal while the list is read again", async () => {
    const calls = open({ [list]: page([web]), "POST /vault/target-declarations/billing/web/dismissal": { status: 409, body: "the declaration changed" } });
    fireEvent.click(await screen.findByRole("button", { name: "Écarter billing/web" }));
    expect(sent(calls)).toEqual([]);
    const reads = () => calls.filter((c) => c.path.startsWith("/vault/target-declarations?")).length;
    const before = reads();
    fireEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Écarter" }));
    await waitFor(() => expect(sent(calls)).toEqual([{ path: "/vault/target-declarations/billing/web/dismissal", body: { digest: "d1" } }]));
    await waitFor(() => expect(reads()).toBe(before + 1));
    expect(await screen.findByText(/the declaration changed/)).toBeTruthy();
  });

  it("says why one is refused, what a namespace is worth, and offers nothing on them", async () => {
    open({ [list]: page([{ ...web, status: "refused", problem: "address_refused", targetHost: undefined, protocol: undefined }, { ...web, name: "db", status: "refused", problem: "from_a_later_version" },
      { ...web, name: "redis", status: "refused", problem: "service_closed" }],
      [{ namespace: "billing", readAt: "2026-12-29T10:00:00Z", problem: "too_many" }, { namespace: "shop", problem: "unreadable" }]) });
    expect(await screen.findByText("Cette adresse n'est pas une cible permise.")).toBeTruthy();
    expect(screen.getByText("raison inconnue de cette console.")).toBeTruthy();
    expect(screen.getByText("Ce service n'est pas ouvert dans la configuration de l'installation.")).toBeTruthy();
    expect(screen.getByText(/« billing ».*trop de cibles.*date du/)).toBeTruthy();
    expect(screen.getByText(/« shop ».*jamais été lu/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Adopter|Écarter/ })).toBeNull();
  });

  it("says that a changed one leaves its first account as it is", async () => {
    open({ [list]: page([{ ...web, digest: "0123456789ab", accountId: "acc_old" }]) });
    expect(await screen.findByText("modifiée depuis l'adoption")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Adopter billing/web" }));
    expect((await screen.findByRole("dialog")).textContent).toMatch(/Le compte acc_old a été adopté avant.*un autre compte/);
    // The plain identifier and name are the first account's: the Vault would refuse them.
    expect((screen.getByLabelText(/Identifiant/) as HTMLInputElement).value).toBe("acc_billing_web_01234567");
    expect((screen.getByLabelText(/^Nom/) as HTMLInputElement).value).toBe("billing/web 01234567");
  });

  it("shows a declared pod, by its name or by its labels", async () => {
    const pods = { namespace: "shop", container: "api", command: ["/bin/sh"], certificateAuthority: "", serverName: "k", nodeAccessAllowed: false };
    open({ [list]: page([{ ...web, protocol: "kubernetes", kubernetes: { ...pods, pod: "api-0" } }, { ...web, name: "api", protocol: "kubernetes", kubernetes: { ...pods, podSelector: "app=api" } }]) });
    expect(await screen.findByText("Pod api-0 de l'espace shop, conteneur api, commande /bin/sh")).toBeTruthy();
    expect(screen.getByText("Pods de l'espace shop portant app=api, conteneur api, commande /bin/sh")).toBeTruthy();
  });

  it("tells an installation without namespaces from one without declarations", async () => {
    open({ [list]: page([], []) });
    expect(await screen.findByText(/Aucun espace de noms Kubernetes n'est autorisé/)).toBeTruthy();
  });

  it("shows on an account where it comes from, and that its declaration is gone", async () => {
    const account = { id: "acc_1", name: "web", username: "app", targetHost: "web:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-12-29T10:00:00Z", hostKeyFingerprint: "SHA256:k" };
    const from = (state: string) => ({ namespace: "billing", name: "web", state });
    open({ "GET /vault/accounts": { body: { items: [{ ...account, declaration: from("withdrawn") }, { ...account, id: "acc_2", declaration: from("current") }, { ...account, id: "acc_3" }], page: 1, pageSize: 20, totalItems: 3 } } }, "accounts");
    expect(await screen.findAllByText("déclaré par l'espace « billing »")).toHaveLength(2);
    expect(screen.getAllByText("sans déclaration")).toHaveLength(1);
  });
});

vi.setConfig({ testTimeout: 15000 });
