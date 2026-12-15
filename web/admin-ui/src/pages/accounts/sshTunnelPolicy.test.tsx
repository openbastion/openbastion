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
const ssh = { id: "acc_ssh", name: "database", username: "operator", targetHost: "db.example:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-12-01T10:00:00Z", sshTunnelPolicy: { destinations: [] } };

function openAccountsTab() { fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 }); }

describe("ADR-0204 account-level SSH local-tunnel policy", () => {
  it("keeps the allowlist empty by default and saves exact host/port destinations", async () => {
    const { api, calls } = fakeApi({
      "GET /vault/accounts": page([ssh]),
      "PUT /vault/accounts/acc_ssh/ssh-tunnel-policy": { body: { sshTunnelPolicy: { destinations: [{ host: "db.internal", port: 5432 }] } } },
    });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Tunnels SSH locaux" }));
    const form = within(await screen.findByRole("dialog"));
    expect(form.getByText(/Aucune destination/)).toBeTruthy();
    fireEvent.click(form.getByRole("button", { name: "Ajouter une destination" }));
    fireEvent.change(form.getByLabelText("Hôte (nom DNS ASCII ou IP)"), { target: { value: "db.internal" } });
    fireEvent.change(form.getByLabelText("Port TCP"), { target: { value: "5432" } });
    fireEvent.click(form.getByRole("button", { name: "Enregistrer les destinations" }));
    expect((await screen.findByRole("status")).textContent).toContain("acc_ssh : destinations des tunnels SSH mises à jour");
    expect(calls.find((call) => call.method === "PUT")).toMatchObject({
      path: "/vault/accounts/acc_ssh/ssh-tunnel-policy",
      body: { sshTunnelPolicy: { destinations: [{ host: "db.internal", port: 5432 }] } },
    });
  });

  it("does not offer local tunnel policy for non-SSH accounts", async () => {
    const rdp = { ...ssh, id: "acc_rdp", protocol: "rdp" };
    const { api } = fakeApi({ "GET /vault/accounts": page([rdp]) });
    signedIn(api, <Accounts />);
    openAccountsTab();
    await screen.findByText("acc_rdp");
    expect(screen.queryByRole("button", { name: "Tunnels SSH locaux" })).toBeNull();
  });

  it("greys the action when the caller lacks the server capability", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([ssh]) });
    render(
      <SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>
        <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { "accounts.list": true, "accounts.sshTunnelPolicy": false })}>
          <Accounts />
        </CapabilitiesContext.Provider>
      </SignedInContext.Provider>,
    );
    openAccountsTab();
    expect((await screen.findByRole("button", { name: "Tunnels SSH locaux" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("rejects duplicate destinations locally and keeps the dialog open", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([ssh]) });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Tunnels SSH locaux" }));
    const form = within(await screen.findByRole("dialog"));
    for (let i = 0; i < 2; i++) {
      fireEvent.click(form.getByRole("button", { name: "Ajouter une destination" }));
      const hosts = form.getAllByLabelText("Hôte (nom DNS ASCII ou IP)");
      const ports = form.getAllByLabelText("Port TCP");
      fireEvent.change(hosts[i], { target: { value: i === 0 ? "DB.INTERNAL." : "db.internal" } });
      fireEvent.change(ports[i], { target: { value: "5432" } });
    }
    fireEvent.click(form.getByRole("button", { name: "Enregistrer les destinations" }));
    await waitFor(() => expect(form.getByText("Une destination hôte/port est déclarée plusieurs fois.")).toBeTruthy());
    expect(calls.some((call) => call.method === "PUT")).toBe(false);
    expect(screen.getByRole("dialog")).toBeTruthy();
  });

  it("keeps the dialog open when the Vault refuses the policy change", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([ssh]), "PUT /vault/accounts/acc_ssh/ssh-tunnel-policy": { status: 403, body: { message: "forbidden" } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Tunnels SSH locaux" }));
    const form = within(await screen.findByRole("dialog"));
    fireEvent.click(form.getByRole("button", { name: "Enregistrer les destinations" }));
    await waitFor(() => expect(form.getByText(/403/)).toBeTruthy());
    expect(screen.getByRole("dialog")).toBeTruthy();
  });
});
