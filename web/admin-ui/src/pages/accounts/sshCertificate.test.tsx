import { afterEach, describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { ReactNode } from "react";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { Accounts } from "./Accounts";

const signedIn = (api: Api, node: ReactNode) => render(<SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>{node}</SignedInContext.Provider>);
const page = (items: unknown[]) => ({ body: { items, page: 1, pageSize: 20, totalItems: items.length } });
const line = 'restrict,pty,cert-authority,principals="openbastion-acc_c" ssh-ed25519 AAAAca';
const certified = { id: "acc_c", name: "web", username: "root", targetHost: "web:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-12-24T10:00:00Z", hostKeyFingerprint: "SHA256:k", sshAuthentication: "certificate", sshAuthorityLine: line };
const stored = { ...certified, id: "acc_p", name: "db", sshAuthentication: "password", sshAuthorityLine: undefined };

const openAccountsTab = () => fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 });
const field = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });

function clipboard(writeText: (text: string) => Promise<void>) {
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
}
afterEach(() => { Reflect.deleteProperty(navigator, "clipboard"); });

async function openForm(api: Api) {
  signedIn(api, <Accounts />);
  openAccountsTab();
  fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
  return screen.findByRole("form", { name: "Enregistrer un compte" });
}

function fill() {
  field("Identifiant", "acc_c");
  field("Nom", "web");
  field("Cible (hôte:port)", "web:22");
  field("Utilisateur sur la cible", "root");
  field(/^Clé d'hôte de la cible/, "ssh-ed25519 AAAAkey");
}

describe("ADR-0226 accounts that open with a certificate", () => {
  it("onboards one without any secret nor rotation, then shows the line to install", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([]), "POST /vault/accounts": { status: 201 }, "GET /vault/accounts/acc_c": { body: certified } });
    const form = await openForm(api);
    field("Secret initial", "typed-before");
    field("Rotation", "scheduled");
    field(/^Compte de réconciliation/, "acc_root");
    field("Ouverture de la cible", "certificate");
    for (const gone of ["Secret initial", "Rotation", /^Compte de réconciliation/, /^Intervalle de rotation/]) expect(screen.queryByLabelText(gone)).toBeNull();
    fill();
    fireEvent.submit(form);
    const dialog = within(await screen.findByRole("dialog"));
    expect((dialog.getByLabelText("Ligne pour la cible") as HTMLTextAreaElement).value).toBe(line);
    expect(dialog.getByText(/possédé par root pour l'utilisateur root/)).toBeTruthy();
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({
      id: "acc_c", name: "web", username: "root", targetHost: "web:22", protocol: "ssh", hostKey: "ssh-ed25519 AAAAkey",
      rotationPolicy: "manual", sshAuthentication: "certificate", approvalRequired: false,
    });
  });

  it("forgets the secret typed before the choice, and takes only the identifiers a certificate can carry", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([]) });
    await openForm(api);
    const id = screen.getByLabelText("Identifiant") as HTMLInputElement;
    field("Identifiant", "acc.1");
    expect(id.validity.patternMismatch).toBe(false);
    field("Secret initial", "typed-before");
    field("Ouverture de la cible", "certificate");
    expect(id.validity.patternMismatch).toBe(true);
    for (const [value, refused] of [["acc_1-b", false], ["acc_1,root", true], ["a".repeat(64), false], ["a".repeat(65), true]] as const) {
      field("Identifiant", value);
      expect(id.validity.patternMismatch, value).toBe(refused);
    }
    field("Ouverture de la cible", "password");
    expect((screen.getByLabelText("Secret initial") as HTMLInputElement).value).toBe("");
  });

  it("says why the Vault refuses, and keeps the form; a VNC account has no such choice", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([]), "POST /vault/accounts": { status: 501, body: "no SSH certificate authority is configured" } });
    const form = await openForm(api);
    field("Ouverture de la cible", "certificate");
    fill();
    fireEvent.submit(form);
    expect((await screen.findByRole("alert")).textContent).toContain("501 — no SSH certificate authority is configured");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect((screen.getByLabelText("Identifiant") as HTMLInputElement).value).toBe("acc_c");
    field("Protocole", "vnc");
    expect(screen.queryByLabelText("Ouverture de la cible")).toBeNull();
    expect(screen.getByLabelText("Secret initial")).toBeTruthy(); // the VNC account has one
  });

  it("keeps sending a password account as before", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([]), "POST /vault/accounts": { status: 201 } });
    const form = await openForm(api);
    fill();
    field("Secret initial", "s");
    fireEvent.submit(form);
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    const sent = calls.find((c) => c.method === "POST")!.body;
    expect(sent).toMatchObject({ initialSecret: btoa("s"), rotationPolicy: "manual" });
    expect(sent).not.toHaveProperty("sshAuthentication");
    await screen.findByRole("status");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("offers the line instead of a rotation, and copies it whole", async () => {
    const written: string[] = [];
    clipboard(async (text) => { written.push(text); });
    const { api } = fakeApi({ "GET /vault/accounts": page([certified, stored]) });
    signedIn(api, <Accounts />);
    openAccountsTab();
    const row = async (id: string) => within((await screen.findByText(id)).closest("tr")!);
    expect((await row("acc_p")).getByRole("button", { name: "Renouveler le secret" })).toBeTruthy();
    expect((await row("acc_p")).queryByRole("button", { name: "Ligne à installer" })).toBeNull();
    const mine = await row("acc_c");
    expect(mine.queryByRole("button", { name: "Renouveler le secret" })).toBeNull();
    expect(mine.getByText("certificat par session")).toBeTruthy();
    fireEvent.click(mine.getByRole("button", { name: "Ligne à installer" }));
    const dialog = within(await screen.findByRole("dialog"));
    fireEvent.click(dialog.getByRole("button", { name: "Copier la ligne" }));
    expect((await dialog.findByRole("status")).textContent).toContain("Ligne copiée");
    expect(written).toEqual([line]);
    fireEvent.click(dialog.getByRole("button", { name: "Fermer" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  // The conversion erases a password for good.
  const convertible = { ...stored, sshAuthorityLine: line.replace("acc_c", "acc_p") };
  async function openConversion(api: Api) {
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Passer en certificat" }));
    return within(await screen.findByRole("dialog"));
  }
  const confirmButton = (dialog: ReturnType<typeof within>) => dialog.getByRole("button", { name: "Effacer et passer en certificat" }) as HTMLButtonElement;

  it("converts only after the line is shown and both words are given", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([convertible]), "PUT /vault/accounts/acc_p/ssh-authentication": { body: { sshAuthentication: "certificate" } } });
    const dialog = await openConversion(api);
    expect((dialog.getByLabelText("Ligne pour la cible") as HTMLTextAreaElement).value).toBe(convertible.sshAuthorityLine);
    expect(dialog.getByRole("status").textContent).toContain("Le mot de passe de root reste valable sur la cible");
    const [installed, erase] = [dialog.getByLabelText("La ligne est installée sur la cible"), dialog.getByLabelText(/^J'efface définitivement/)];
    const form = dialog.getByRole("form");
    expect(confirmButton(dialog).disabled).toBe(true);
    fireEvent.click(erase);
    expect(confirmButton(dialog).disabled).toBe(true);
    fireEvent.submit(form);
    fireEvent.click(erase);
    fireEvent.click(installed);
    expect(confirmButton(dialog).disabled).toBe(true);
    fireEvent.submit(form);
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
    fireEvent.click(erase);
    fireEvent.click(confirmButton(dialog));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.filter((c) => c.method === "PUT").map((c) => c.body)).toEqual([{ sshAuthentication: "certificate", eraseStoredPassword: true }]);
    expect((await screen.findByText(/^acc_p s'ouvre par certificat/)).textContent).toContain("coupez les mots de passe sur la cible");
    expect(calls.filter((c) => c.method === "GET" && c.path.startsWith("/vault/accounts?")).length).toBeGreaterThan(1); // read again
  });

  it("keeps the dialog and says why the Vault refuses", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([convertible]), "PUT /vault/accounts/acc_p/ssh-authentication": { status: 409, body: "the account is the reconciliation account of another one" } });
    const dialog = await openConversion(api);
    fireEvent.click(dialog.getByLabelText("La ligne est installée sur la cible"));
    fireEvent.click(dialog.getByLabelText(/^J'efface définitivement/));
    fireEvent.click(confirmButton(dialog));
    expect((await dialog.findByRole("alert")).textContent).toContain("409 — the account is the reconciliation account");
    fireEvent.click(dialog.getByRole("button", { name: "Annuler" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("offers no conversion without a line from the Vault, nor for an account already converted", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([stored, certified]) });
    signedIn(api, <Accounts />);
    openAccountsTab();
    await screen.findByText("acc_c");
    expect(screen.queryByRole("button", { name: "Passer en certificat" })).toBeNull();
  });

  it("says when the browser refuses the copy, and when the Vault has no line", async () => {
    clipboard(() => Promise.reject(new Error("denied")));
    const without = { ...certified, id: "acc_n", sshAuthorityLine: undefined };
    const { api } = fakeApi({ "GET /vault/accounts": page([certified, without]) });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click((await screen.findAllByRole("button", { name: "Ligne à installer" }))[0]);
    let dialog = within(await screen.findByRole("dialog"));
    fireEvent.click(dialog.getByRole("button", { name: "Copier la ligne" }));
    expect((await dialog.findByRole("alert")).textContent).toContain("Sélectionnez la ligne");
    expect(dialog.queryByRole("status")).toBeNull();
    fireEvent.click(dialog.getByRole("button", { name: "Fermer" }));
    fireEvent.click((await screen.findAllByRole("button", { name: "Ligne à installer" }))[1]);
    dialog = within(await screen.findByRole("dialog"));
    expect(dialog.getByRole("status").textContent).toContain("n'a pas d'autorité SSH configurée");
    expect(dialog.queryByRole("button", { name: "Copier la ligne" })).toBeNull();
  });
});
