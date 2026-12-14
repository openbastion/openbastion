import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { ReactNode } from "react";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { fakeApi } from "../../test-helpers";
import { Accounts } from "./Accounts";

const signedIn = (api: Api, node: ReactNode) => render(<SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>{node}</SignedInContext.Provider>);
const page = (items: unknown[]) => ({ body: { items, page: 1, pageSize: 20, totalItems: items.length } });
const ssh = { id: "acc_ssh", name: "database", username: "operator", targetHost: "db.example:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-12-01T10:00:00Z", browserSftpPolicy: { uploadEnabled: false, downloadEnabled: false } };

function openAccountsTab() { fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 }); }

describe("ADR-0202 account-level browser SFTP policy", () => {
  it("keeps both directions disabled by default and saves the two independent grants", async () => {
    const { api, calls } = fakeApi({
      "GET /vault/accounts": page([ssh]),
      "PUT /vault/accounts/acc_ssh/browser-sftp-policy": { body: { browserSftpPolicy: { uploadEnabled: true, downloadEnabled: false } } },
    });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByText("Transferts SFTP navigateur"));
    const form = within(await screen.findByRole("dialog"));
    const upload = form.getByLabelText("Envoyer des fichiers vers la cible") as HTMLInputElement;
    const download = form.getByLabelText("Télécharger des fichiers depuis la cible") as HTMLInputElement;
    expect(upload.checked).toBe(false);
    expect(download.checked).toBe(false);
    fireEvent.click(upload);
    fireEvent.click(form.getByRole("button", { name: "Enregistrer les autorisations SFTP" }));
    expect((await screen.findByRole("status")).textContent).toContain("acc_ssh : autorisations SFTP navigateur mises à jour");
    expect(calls.find((call) => call.method === "PUT")).toMatchObject({
      path: "/vault/accounts/acc_ssh/browser-sftp-policy",
      body: { browserSftpPolicy: { uploadEnabled: true, downloadEnabled: false } },
    });
  });

  it("does not offer the SSH SFTP policy action for a non-SSH account", async () => {
    const rdp = { ...ssh, id: "acc_rdp", protocol: "rdp" };
    const { api } = fakeApi({ "GET /vault/accounts": page([rdp]) });
    signedIn(api, <Accounts />);
    openAccountsTab();
    await screen.findByText("acc_rdp");
    expect(screen.queryByRole("button", { name: "Transferts SFTP navigateur" })).toBeNull();
  });

  it("greys the action when the caller lacks the server capability", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([ssh]) });
    render(
      <SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>
        <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { "accounts.list": true, "accounts.browserSFTPPolicy": false })}>
          <Accounts />
        </CapabilitiesContext.Provider>
      </SignedInContext.Provider>,
    );
    openAccountsTab();
    const action = await screen.findByRole("button", { name: "Transferts SFTP navigateur" });
    expect((action as HTMLButtonElement).disabled).toBe(true);
  });

  it("keeps the dialog open when the Vault refuses the policy change", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([ssh]), "PUT /vault/accounts/acc_ssh/browser-sftp-policy": { status: 403, body: { message: "forbidden" } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByText("Transferts SFTP navigateur"));
    const form = within(await screen.findByRole("dialog"));
    fireEvent.click(form.getByLabelText("Télécharger des fichiers depuis la cible"));
    fireEvent.click(form.getByRole("button", { name: "Enregistrer les autorisations SFTP" }));
    await waitFor(() => expect(form.getByText(/403/)).toBeTruthy());
    expect(screen.getByRole("dialog")).toBeTruthy();
  });
});
