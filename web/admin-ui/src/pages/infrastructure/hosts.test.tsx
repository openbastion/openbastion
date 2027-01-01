import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Infrastructure, type InfrastructureView } from "./Infrastructure";
import { HostEvent, MonitoredHost } from "../../shared/api";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { SignedInContext } from "../../shared/session";
import { fakeApi, fakeToken } from "../../test-helpers";

const host = (over: Partial<MonitoredHost>): MonitoredHost => ({ id: "hst_1", name: "web-1", site: "", addresses: ["web-1.example", "10.0.0.1"], status: "reporting", createdBy: "u", createdAt: "2027-01-01T00:00:00Z", lastSeenAt: "2027-01-01T00:00:00Z", behindSeconds: 0, ...over });
const event = (over: Partial<HostEvent>): HostEvent => ({ id: 1, host: "web-1", receivedAt: "2027-01-01T00:00:01Z", kind: "ssh.login", at: "2027-01-01T00:00:00Z", account: "alice", method: "publickey", address: "192.0.2.7", port: 1, ...over });
const given = { host: host({ status: "pending" }), enrollment: { server: "hosts.example:8444", trustDomain: "openbastion", authority: "PEM", token: "obh_once", expiresAt: "2027-01-01T00:10:00Z" } };
const all = { "hosts.read": true, "hosts.manage": true, "hosts.telemetry": true };

function show(view: InfrastructureView, routes: Parameters<typeof fakeApi>[0], granted: Record<string, boolean> = all) {
  const { api, calls } = fakeApi(routes);
  api.setToken(fakeToken("operator", []));
  const who = { sub: "u", username: "operator", roles: [], exp: 9999999999 };
  render(
    <SignedInContext.Provider value={{ api, who, signOut: () => undefined }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom("ready", granted)}><Infrastructure view={view} /></CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
  return calls;
}
const row = (text: string) => within(screen.getByText(text).closest("tr") as HTMLElement);

describe("Hôtes surveillés (ADR-0251)", () => {
  it("says of each host whether it is heard, and what its agent says of itself", async () => {
    show("hosts", { "GET /hosts": { body: { items: [
      host({ agentVersion: "<b>v1</b>", agentArch: "amd64", behindSeconds: 600 }), host({ id: "2", name: "db-1", site: "lyon", status: "silent", behindSeconds: 600 }),
      host({ id: "3", name: "old", status: "revoked", revokedBy: "root", revokedAt: "2027-01-01T00:00:00Z" }),
    ] } } });
    await screen.findByText("web-1");
    expect(row("web-1").getByText("Surveillé")).toBeTruthy();
    expect(row("web-1").getByText("<b>v1</b> · amd64")).toBeTruthy();
    expect(row("web-1").getByText("en retard de 10 min sur le journal")).toBeTruthy();
    expect(row("db-1").getByText("Silencieux")).toBeTruthy();
    expect(row("db-1").getByText("site lyon")).toBeTruthy();
    expect(row("db-1").queryByText(/en retard/)).toBeNull();
    expect(screen.queryByText("old")).toBeNull();
    fireEvent.click(screen.getByLabelText("Afficher les hôtes retirés"));
    expect(row("old").queryByRole("button")).toBeNull();
  });

  it("declares a host with its addresses and its site, then shows the enrolment once", async () => {
    const calls = show("hosts", { "GET /hosts": { body: { items: [] } }, "GET /sites": { body: { items: [{ name: "lyon", agents: [] }] } }, "POST /hosts": { status: 201, body: given } });
    await screen.findByText(/^Aucun hôte surveillé/);
    fireEvent.click(screen.getByRole("button", { name: "Surveiller un hôte" }));
    fireEvent.change(screen.getByLabelText(/^Nom/), { target: { value: "web-1" } });
    fireEvent.change(screen.getByLabelText(/^Adresses/), { target: { value: " web-1.example\n10.0.0.1,\n" } });
    fireEvent.change(await screen.findByLabelText(/^Site isolé/), { target: { value: "lyon" } });
    fireEvent.submit(screen.getByRole("form", { name: "Surveiller un hôte" }));
    const text = await screen.findByLabelText<HTMLTextAreaElement>("Texte d’enrôlement");
    expect(JSON.parse(atob(text.value))).toEqual(given.enrollment);
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ name: "web-1", addresses: ["web-1.example", "10.0.0.1"], site: "lyon" });
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByLabelText("Texte d’enrôlement")).toBeNull());
    expect(document.body.textContent).not.toContain(text.value);
  });

  it("removes a host after a confirmation, and shows a refusal as the server says it", async () => {
    const calls = show("hosts", { "GET /hosts": { body: { items: [host({})] } }, "POST /hosts/web-1/revocation": { status: 503, body: "the audit does not answer: nothing was done" } });
    fireEvent.click(await screen.findByRole("button", { name: "Retirer web-1" }));
    expect(calls.some((c) => c.method === "POST")).toBe(false);
    fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Retirer" }));
    expect(await screen.findByText("503 — the audit does not answer: nothing was done")).toBeTruthy();
    expect(screen.queryByText("Hôte web-1 retiré.")).toBeNull();
  });

  it("gives another token to a host whose agent has not enrolled", async () => {
    show("hosts", { "GET /hosts": { body: { items: [host({ status: "pending" })] } }, "POST /hosts/web-1/enrollment": { body: given } });
    fireEvent.click(await screen.findByRole("button", { name: "Nouveau jeton pour web-1" }));
    expect(await screen.findByLabelText("Texte d’enrôlement")).toBeTruthy();
  });

  it("says when the installation monitors nothing", async () => {
    show("hosts", { "GET /hosts": { status: 501, body: "no" } });
    expect(await screen.findByText(/Host Telemetry n’y est pas activé/)).toBeTruthy();
  });

  it("has each tab for who may read it only", async () => {
    show("overview", { "GET /vault/accounts": { body: { page: 1, pageSize: 1, totalItems: 0, items: [] } } }, { "hosts.telemetry": true });
    expect(screen.getByRole("tab", { name: "Activité des hôtes" })).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "Hôtes surveillés" })).toBeNull();
  });
});

describe("Activité des hôtes (ADR-0251)", () => {
  it("says where each login came from, and never that a claim is a session", async () => {
    show("hostEvents", { "GET /host-events": { body: { nextCursor: "", items: [
      event({ id: 1, account: "ours", origin: "session", claimedSession: "session_a" }), event({ id: 2, account: "shared", origin: "bastion" }),
      event({ id: 3, account: "forged", origin: "outside", claimedSession: "session_b", claimRefused: "other_host" }), event({ id: 4, account: "waiting", origin: "pending", claimedSession: "session_c" }),
      event({ id: 5, account: "direct", origin: "outside" }), event({ id: 6, account: "before" }),
      event({ id: 7, kind: "ssh.login_failed", account: undefined, count: 12, until: "2027-01-01T00:01:00Z" }),
      event({ id: 8, kind: "sudo.command", account: "bob", method: undefined, address: undefined, target: "root", program: "/usr/bin/id", refused: true }),
      event({ id: 9, kind: "collection.lost", account: undefined, method: undefined, address: undefined, reason: "journal_erased", until: "2027-01-01T00:01:00Z" }),
    ] } } });
    await screen.findByText("ours");
    expect(row("ours").getByText("session session_a")).toBeTruthy();
    expect(row("shared").getByText("session non identifiée")).toBeTruthy();
    expect(row("forged").getByText("Hors d’OpenBastion")).toBeTruthy();
    expect(row("forged").getByText("se disait la session session_b : elle visait un autre hôte")).toBeTruthy();
    expect(row("waiting").getByText("dit être la session session_c")).toBeTruthy();
    expect(row("waiting").queryByText("Session")).toBeNull();
    expect(row("direct").queryByText(/se disait/)).toBeNull();
    expect(row("before").queryByText(/OpenBastion/)).toBeNull();
    expect(row("compte inconnu de l’hôte").getByText(/12 fois/)).toBeTruthy();
    expect(row("bob").getByText("/usr/bin/id · avec les droits de root · refusée")).toBeTruthy();
    expect(screen.getByText(/le journal de l’hôte a été effacé avant d’être lu/)).toBeTruthy();
  });

  it("says what changed on the host beside its logins", async () => {
    show("hostEvents", { "GET /host-events": { body: { nextCursor: "", items: [
      { id: 1, host: "web-1", receivedAt: "2027-01-01T00:00:00Z", at: "2027-01-01T00:00:00Z", kind: "account.added", account: "mallory", uid: 0 },
      { id: 2, host: "web-1", receivedAt: "2027-01-01T00:00:00Z", at: "2027-01-01T00:00:00Z", kind: "account.added", account: "carol", uid: 1002 },
      { id: 3, host: "web-1", receivedAt: "2027-01-01T00:00:00Z", at: "2027-01-01T00:00:00Z", kind: "group.joined", account: "bob", target: "sudo" },
      { id: 4, host: "web-1", receivedAt: "2027-01-01T00:00:00Z", at: "2027-01-01T00:00:00Z", kind: "ssh_key.added", account: "alice", key: "SHA256:abc" },
      { id: 5, host: "web-1", receivedAt: "2027-01-01T00:00:00Z", at: "2027-01-01T00:00:00Z", kind: "file.changed", file: { path: "/etc/sudoers", state: "changed", owner: "root", mode: "0440", size: 1 } },
      { id: 6, host: "web-1", receivedAt: "2027-01-01T00:00:00Z", at: "2027-01-01T00:00:00Z", kind: "watch.stopped", watch: "keys" },
    ] } } });
    await screen.findByText("mallory");
    expect(row("mallory").getByText("numéro 0 : tous les droits de root")).toBeTruthy();
    expect(row("carol").getByText("numéro 1002")).toBeTruthy();
    expect(row("bob").getByText("groupe sudo")).toBeTruthy();
    expect(row("alice").getByText("SHA256:abc")).toBeTruthy();
    expect(screen.getByText("/etc/sudoers (modifié) · à root, droits 0440")).toBeTruthy();
    expect(row("clés SSH autorisées").getByText("Surveillance interrompue")).toBeTruthy();
  });

  it("says who came to a Windows host, and what became of its accounts", async () => {
    const at = { host: "win-1", receivedAt: "2027-01-01T00:00:00Z", at: "2027-01-01T00:00:00Z" };
    show("hostEvents", { "GET /host-events": { body: { nextCursor: "", items: [
      { id: 1, ...at, kind: "remote.login", account: "ours", method: "rdp", address: "10.0.0.9", origin: "session", claimedSession: "session_a" },
      { id: 2, ...at, kind: "remote.login", account: "direct", method: "network", address: "10.0.0.8", count: 3, until: "2027-01-01T00:01:00Z", origin: "outside" },
      { id: 3, ...at, kind: "remote.login_failed", method: "network", address: "10.0.0.7", count: 12, until: "2027-01-01T00:01:00Z" },
      { id: 4, ...at, kind: "account.renamed", account: "Mallory Two", target: "mallory", uid: 1004 },
      { id: 5, ...at, kind: "account.password_reset", account: "alice", uid: 1001 },
      { id: 6, ...at, kind: "watch.stopped", watch: "logins" },
      { id: 7, ...at, kind: "collection.lost", reason: "reader_stopped", until: "2027-01-01T00:01:00Z" },
    ] } } });
    await screen.findByText("ours");
    expect(row("ours").getByText("bureau à distance")).toBeTruthy();
    expect(row("ours").getByText("Session")).toBeTruthy();
    expect(row("direct").getByText(/^administrateur, par le réseau · 3 fois/)).toBeTruthy();
    expect(row("direct").getByText("Hors d’OpenBastion")).toBeTruthy();
    expect(row("compte inconnu de l’hôte").getByText(/12 fois/)).toBeTruthy();
    expect(row("Mallory Two").getByText("s’appelait mallory · numéro 1004")).toBeTruthy();
    expect(row("alice").getByText("Mot de passe réinitialisé")).toBeTruthy();
    expect(row("connexions").getByText("Surveillance interrompue")).toBeTruthy();
    expect(screen.getByText(/ne tournait pas/)).toBeTruthy();
  });

  it("reads once when it opens, then what is asked for, and keeps the same period for the next page", async () => {
    const calls = show("hostEvents", { "GET /host-events": { body: { nextCursor: "1.2", items: [event({})] } } });
    await screen.findByText("alice");
    expect(calls).toHaveLength(1);
    fireEvent.change(screen.getByLabelText("Hôte"), { target: { value: " web-1 " } });
    fireEvent.change(screen.getByLabelText("Origine"), { target: { value: "outside" } });
    fireEvent.change(screen.getByLabelText("Période"), { target: { value: "7" } });
    expect(calls).toHaveLength(1);
    fireEvent.submit(screen.getByRole("form", { name: "Filtres de l’activité des hôtes" }));
    await waitFor(() => expect(calls).toHaveLength(2));
    fireEvent.click(await screen.findByRole("button", { name: "Plus anciens" }));
    await waitFor(() => expect(calls).toHaveLength(3));
    const [, second, third] = calls.map((c) => new URLSearchParams(c.path.split("?")[1]));
    expect([second.get("host"), second.get("origin"), second.has("kind"), second.has("cursor")]).toEqual(["web-1", "outside", false, false]);
    expect(Date.parse(second.get("to") ?? "") - Date.parse(second.get("from") ?? "")).toBe(7 * 24 * 3600 * 1000);
    expect(third.get("cursor")).toBe("1.2");
    third.delete("cursor");
    expect(third.toString()).toBe(second.toString());
    await waitFor(() => expect(screen.getAllByText("alice")).toHaveLength(2));
  });

  it("tells who may read one host to name it", async () => {
    show("hostEvents", { "GET /host-events": { status: 403, body: "access denied" } });
    expect(await screen.findByText(/indiquez le nom d’un hôte/)).toBeTruthy();
  });
});
