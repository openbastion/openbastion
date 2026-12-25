import { describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { ReactNode } from "react";
import { Api } from "../shared/api";
import { SignedInContext } from "../shared/session";
import { Accounts } from "./accounts/Accounts";
import { ResourceTable } from "./accounts/ResourceTable";
import { Recording } from "./audit/Recording";
import { Sessions } from "./sessions/Sessions";
import { PolicyForm } from "./policies/Policies";
import { fakeApi } from "../test-helpers";
import { cn, dataTableClass, surfaceClass } from "@openbastion/ui";
import { referenceAccountTableClass, referenceMockTableClass, referenceTableClass } from "../shared/ui/reference-classes";

const signedIn = (api: Api, node: ReactNode) => render(<SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>{node}</SignedInContext.Provider>);

// The reference screen opens on the resource view; the account actions live in the "Comptes" tab.
function openAccountsTab() {
  fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 });
}

describe("Accounts", () => {
  const account = { id: "acc_1", name: "prod db", username: "root", targetHost: "db:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-10-30T10:00:00Z" };

  it("starts a session request from the resource row", () => {
    const request = vi.fn();
    render(<ResourceTable accounts={[account]} onOpen={vi.fn()} onRequest={request} />);
    fireEvent.click(screen.getByRole("button", { name: "Demander une session" }));
    expect(request).toHaveBeenCalledWith(account);
  });

  it("lists the accounts, and rotates one on its target", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": { body: { items: [account], page: 1, pageSize: 20, totalItems: 1 } }, "POST /vault/accounts/acc_1/rotate": { status: 202, body: "" } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    expect(await screen.findByText("prod db")).toBeTruthy();
    fireEvent.click(screen.getByText("Renouveler le secret"));
    expect(screen.getByRole("alertdialog").textContent).toContain("compte de réconciliation");
    expect(calls.some((call) => call.method === "POST" && call.path.endsWith("/rotate"))).toBe(false);
    fireEvent.click(screen.getByText("Renouveler le secret", { selector: "[role=alertdialog] button" }));
    expect((await screen.findByRole("status")).textContent).toContain("Secret de acc_1 renouvelé sur la cible");
    expect(calls.some((c) => c.method === "POST" && c.path === "/vault/accounts/acc_1/rotate")).toBe(true);
  });


  it("opens a session request from an account with its account and protocol locked (ADR-0199)", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": { body: { items: [account], page: 1, pageSize: 20, totalItems: 1 } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Demander une session" }));
    expect((screen.getByLabelText("Compte") as HTMLInputElement).value).toBe("acc_1");
    expect((screen.getByLabelText("Compte") as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByLabelText("Protocole du compte") as HTMLSelectElement).value).toBe("ssh");
    expect((screen.getByLabelText("Protocole du compte") as HTMLSelectElement).disabled).toBe(true);
  });

  it("requires explicit confirmation before disabling a privileged account", async () => {
    const { api, calls } = fakeApi({
      "GET /vault/accounts": { body: { items: [account], page: 1, pageSize: 20, totalItems: 1 } },
      "DELETE /vault/accounts/acc_1": { status: 200, body: "{}" },
    });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByText("Désactiver"));
    expect(screen.getByRole("alertdialog").textContent).toContain("ne pourra plus être utilisé");
    expect(calls.some((call) => call.method === "DELETE")).toBe(false);
    fireEvent.click(screen.getByText("Désactiver le compte"));
    expect((await screen.findByRole("status")).textContent).toContain("acc_1 désactivé");
    expect(calls.some((call) => call.method === "DELETE" && call.path === "/vault/accounts/acc_1")).toBe(true);
  });

  it("presents account filters as an accessible rule builder and reports active criteria", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": { body: { items: [account], page: 1, pageSize: 20, totalItems: 1 } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    const trigger = await screen.findByRole("button", { name: /Filtres avancés/ });
    // The rule builder starts closed: the inventory is what the screen exists to show.
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByLabelText("Constructeur de filtres")).toBeNull();
    expect(screen.getByLabelText("Filtrer les comptes de cette page")).toBeTruthy();
    fireEvent.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByLabelText("Constructeur de filtres")).toBeTruthy();
    expect(screen.getByLabelText("Règles de filtrage")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "+ Ajouter un filtre" }));
    expect(screen.getByLabelText("Champ de la règle 1")).toBeTruthy();
    expect(screen.getByLabelText("Valeur de la règle 1")).toBeTruthy();
    expect(screen.getByLabelText("1 filtre(s) actif(s)").textContent).toBe("1");
    fireEvent.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByLabelText("Constructeur de filtres")).toBeNull();
    fireEvent.click(trigger);
    expect(screen.getByLabelText("Constructeur de filtres")).toBeTruthy();
  });

  it("filters only the accounts on the loaded page without making another API request", async () => {
    const rows = [account, { ...account, id: "acc_2", name: "web frontend", targetHost: "web:22" }, { ...account, id: "acc_3", name: "cache", targetHost: "redis:6379", protocol: "ssh" }];
    const { api, calls } = fakeApi({ "GET /vault/accounts": { body: { items: rows, page: 1, pageSize: 20, totalItems: 27 } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    expect(await screen.findByText("prod db")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Filtrer les comptes de cette page"), { target: { value: "web" } });
    expect(screen.getByText("web frontend")).toBeTruthy();
    expect(screen.queryByText("prod db")).toBeNull();
    expect(screen.queryByText("cache")).toBeNull();
    expect(screen.getByText(/1 sur 3 compte\(s\)/).textContent).toContain("1 sur 3 compte(s)");
    expect(screen.getByText(/recherche et critères limités aux comptes de cette page/)).toBeTruthy();
    expect(calls.filter((call) => call.method === "GET" && call.path.startsWith("/vault/accounts")).length).toBe(1);
  });

  it("says why a rotation is refused", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": { body: { items: [account], page: 1, pageSize: 20, totalItems: 1 } }, "POST /vault/accounts/acc_1/rotate": { status: 409, body: "the account has no usable reconciliation account: it cannot be rotated" } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByText("Renouveler le secret"));
    fireEvent.click(screen.getByText("Renouveler le secret", { selector: "[role=alertdialog] button" }));
    expect((await screen.findByRole("alert")).textContent).toContain("409 — the account has no usable reconciliation account");
    expect(screen.getByRole("alertdialog")).toBeTruthy();
  });

  it("onboards an account with its secret as bytes, and never shows it again", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": { body: { items: [], page: 1, pageSize: 20, totalItems: 0 } }, "POST /vault/accounts": { status: 201, body: {} } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
    const form = await screen.findByRole("form", { name: "Enregistrer un compte" });
    const field = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
    field("Identifiant", "acc_2");
    field("Nom", "web");
    field("Cible (hôte:port)", "web:22");
    field("Utilisateur sur la cible", "admin");
    field("Secret initial", "s3cr3t-é");
    field("Compte de réconciliation (même cible ; vide : pas de rotation — obligatoire pour une rotation planifiée)", "acc_root");
    field("Clé d'hôte de la cible (relevée sur la cible : /etc/ssh/ssh_host_ed25519_key.pub), ou autorité : @cert-authority <nom> <clé de l'autorité>", "ssh-ed25519 AAAAkey");
    fireEvent.submit(form);
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/vault/accounts")).toBe(true));
    const sent = calls.find((c) => c.method === "POST" && c.path === "/vault/accounts")!.body as Record<string, string>;
    expect(sent).toMatchObject({ id: "acc_2", protocol: "ssh", targetHost: "web:22", reconciliationAccountId: "acc_root", hostKey: "ssh-ed25519 AAAAkey" });
    expect(sent).not.toHaveProperty("rotationIntervalDays"); // not a scheduled account
    expect(new TextDecoder().decode(Uint8Array.from(atob(sent.initialSecret), (c) => c.charCodeAt(0)))).toBe("s3cr3t-é");
    expect((screen.getByLabelText("Secret initial") as HTMLInputElement).value).toBe("");
  });
});

describe("Accounts — host key (ADR-0039)", () => {
  const pinned = { id: "acc_1", name: "prod db", username: "root", targetHost: "db:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-10-30T10:00:00Z", hostKey: "ssh-ed25519 AAAAold", hostKeyFingerprint: "SHA256:old" };
  const unpinned = { ...pinned, id: "acc_2", hostKey: "", hostKeyFingerprint: "" };

  it("shows each account's fingerprint, and the accounts that are not pinned", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": { body: { items: [pinned, unpinned], page: 1, pageSize: 20, totalItems: 2 } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    const table = await screen.findByRole("table");
    expect(table.getAttribute("data-slot")).toBe("data-table");
    // The data table's classes, composed with the reference table's: `cn` keeps the reference width and
    // size in place of the data table's, as the cascade did (ADR-0167, family 25). The mockup's table
    // comes last (family 29): its header size, tracking and case replace the reference header's.
    const classes = table.className.split(" ");
    expect(classes).toEqual(cn(dataTableClass, referenceTableClass, referenceMockTableClass, referenceAccountTableClass).split(" "));
    expect(classes).toEqual(expect.arrayContaining(["[&_thead_th]:text-[0.68rem]", "[&_thead_th]:tracking-[0.02em]", "[&_thead_th]:normal-case", "w-full", "min-w-[60rem]"]));
    expect(classes).not.toContain("[&_thead_th]:uppercase");
    expect(await screen.findByText("SHA256:old")).toBeTruthy();
    expect(screen.getByText("non épinglée")).toBeTruthy();
    expect(screen.getByText("Épingler la clé d'hôte")).toBeTruthy();
    expect(screen.getByText("Changer la clé d'hôte")).toBeTruthy();
  });

  it("re-pins with the key typed, and says the new fingerprint; cancelled, it sends nothing", async () => {
    const { api, calls } = fakeApi({
      "GET /vault/accounts": { body: { items: [pinned], page: 1, pageSize: 20, totalItems: 1 } },
      "PUT /vault/accounts/acc_1/host-key": { body: { hostKeyFingerprint: "SHA256:new" } },
    });
    const prompt = window.prompt;
    try {
      window.prompt = () => null;
      signedIn(api, <Accounts />);
    openAccountsTab();
      fireEvent.click(await screen.findByText("Changer la clé d'hôte"));
      expect(calls.some((c) => c.method === "PUT")).toBe(false);

      let asked = "";
      window.prompt = (msg?: string) => { asked = msg ?? ""; return "ssh-ed25519 AAAAnew"; };
      fireEvent.click(screen.getByText("Changer la clé d'hôte"));
      expect((await screen.findByRole("status")).textContent).toContain("Clé d'hôte de acc_1 épinglée : SHA256:new");
      expect(asked).toContain("Elle remplace SHA256:old");
      expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ hostKey: "ssh-ed25519 AAAAnew" });
    } finally {
      window.prompt = prompt;
    }
  });
});

describe("Accounts — scheduled rotation (ADR-0040)", () => {
  it("asks for an interval only for a scheduled account, and sends it as a number", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": { body: { items: [], page: 1, pageSize: 20, totalItems: 0 } }, "POST /vault/accounts": { status: 201, body: {} } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
    const form = await screen.findByRole("form", { name: "Enregistrer un compte" });
    const label = "Intervalle de rotation (jours, 1 à 365)";
    expect(screen.queryByLabelText(label)).toBeNull();
    const field = (l: string, value: string) => fireEvent.change(screen.getByLabelText(l), { target: { value } });
    field("Rotation", "scheduled");
    field(label, "7");
    for (const [l, v] of [["Identifiant", "acc_3"], ["Nom", "db"], ["Cible (hôte:port)", "db:22"], ["Utilisateur sur la cible", "app"], ["Secret initial", "s"],
      ["Compte de réconciliation (même cible ; vide : pas de rotation — obligatoire pour une rotation planifiée)", "acc_root"],
      ["Clé d'hôte de la cible (relevée sur la cible : /etc/ssh/ssh_host_ed25519_key.pub), ou autorité : @cert-authority <nom> <clé de l'autorité>", "ssh-ed25519 AAAAkey"]]) field(l, v);
    fireEvent.submit(form);
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    expect(calls.find((c) => c.method === "POST")!.body).toMatchObject({ rotationPolicy: "scheduled", rotationIntervalDays: 7 });
  });

  it("shows a scheduled account's cadence and next rotation", async () => {
    const acc = { id: "acc_1", name: "db", username: "app", targetHost: "db:22", protocol: "ssh", rotationPolicy: "scheduled", createdAt: "2026-10-30T10:00:00Z",
      rotationIntervalDays: 30, nextRotationAt: "2026-11-29T10:00:00Z", hostKeyFingerprint: "SHA256:k" };
    const { api } = fakeApi({ "GET /vault/accounts": { body: { items: [acc], page: 1, pageSize: 20, totalItems: 1 } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    expect((await screen.findByText(/tous les 30 j/)).textContent).toContain("prochaine : 2026-11-29T10:00:00Z");
    expect(screen.queryByText(/en échec/)).toBeNull();
  });

  it("shows an account whose scheduled rotations keep failing (ADR-0041)", async () => {
    const acc = { id: "acc_1", name: "db", username: "app", targetHost: "db:22", protocol: "ssh", rotationPolicy: "scheduled", createdAt: "2026-10-30T10:00:00Z",
      rotationIntervalDays: 30, nextRotationAt: "2026-11-29T10:00:00Z", hostKeyFingerprint: "SHA256:k", rotationFailures: 4 };
    const { api } = fakeApi({ "GET /vault/accounts": { body: { items: [acc], page: 1, pageSize: 20, totalItems: 1 } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    expect((await screen.findByText("en échec (4)")).className).toContain("warn");
  });

  it("shows an account that owes a rotation after use (ADR-0044)", async () => {
    const acc = { id: "acc_1", name: "db", username: "app", targetHost: "db:22", protocol: "ssh", rotationPolicy: "post_use", createdAt: "2026-10-30T10:00:00Z",
      hostKeyFingerprint: "SHA256:k", rotationOwedSince: "2026-10-31T09:00:00Z" };
    const { api } = fakeApi({ "GET /vault/accounts": { body: { items: [acc, { ...acc, id: "acc_2", name: "web", rotationOwedSince: undefined }], page: 1, pageSize: 20, totalItems: 2 } } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    expect((await screen.findAllByText("renouvellement dû")).length).toBe(1);
  });
});

describe("Recording navigation", () => {
  it("loads the requested session recording when opened from the Sessions workspace", async () => {
    const page = { sessionId: "sess_from_search", page: 1, pageSize: 100, totalEntries: 1, entries: [{ timestamp: "2026-11-17T08:00:00Z", command: "id" }] };
    const { api, calls } = fakeApi({ "GET /sessions/sess_from_search/recording?page=1&pageSize=100": { body: page } });
    signedIn(api, <Recording requestedSessionId="sess_from_search" />);
    expect(await screen.findByText("id")).toBeTruthy();
    expect(calls.filter((call) => call.method === "GET" && call.path.includes("/recording?")).length).toBe(1);
  });
});

describe("Recording", () => {
  it("shows the commands typed, as text — never as markup", async () => {
    const page = { sessionId: "s1", page: 1, pageSize: 100, totalEntries: 2, entries: [
      { timestamp: "2026-10-30T10:00:00Z", command: "whoami" },
      { timestamp: "2026-10-30T10:00:01Z", command: `<img src=x onerror="alert(1)">` },
    ] };
    const { api, calls } = fakeApi({ "GET /sessions/s1/recording": { body: page } });
    const { container } = signedIn(api, <Recording />);
    fireEvent.change(screen.getByLabelText("Session"), { target: { value: "s1" } });
    fireEvent.click(screen.getByText("Relire"));
    expect(await screen.findByText("whoami")).toBeTruthy();
    expect(screen.getByText(`<img src=x onerror="alert(1)">`)).toBeTruthy();
    expect(container.querySelector("img")).toBeNull();
    expect(calls[0].path).toBe("/sessions/s1/recording?page=1&pageSize=100");
  });

  it("says when the read is refused", async () => {
    const { api } = fakeApi({ "GET /sessions/s1/recording": { status: 403, body: "forbidden" } });
    signedIn(api, <Recording />);
    fireEvent.change(screen.getByLabelText("Session"), { target: { value: "s1" } });
    fireEvent.click(screen.getByText("Relire"));
    expect((await screen.findByRole("alert")).textContent).toContain("403 — forbidden");
  });
});

describe("Sessions", () => {
  it("lists the requests to decide, and approves one", async () => {
    const req = { id: "sess_1", status: "pending_approval", protocol: "ssh", requestedBy: "bob", privilegedAccountId: "acc_1", justification: "incident 42", breakGlass: true, expiresAt: "2026-10-30T11:00:00Z" };
    const { api, calls } = fakeApi({ "GET /sessions": { body: { items: [req], page: 1, pageSize: 50, totalItems: 1 } }, "POST /sessions/sess_1/approve": { body: req } });
    signedIn(api, <Sessions />);
    expect(await screen.findByText("incident 42")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Approuver la session sess_1" }));
    expect(screen.getByRole("alertdialog").textContent).toContain("Justification : incident 42");
    expect(calls.some((call) => call.path.endsWith("/approve"))).toBe(false);
    fireEvent.click(screen.getByText("Confirmer l'approbation"));
    expect((await screen.findByRole("status")).textContent).toContain("sess_1 approuvée");
    expect(calls[0].path).toBe("/sessions?status=pending_approval");
  });
});

describe("Sessions — the queue and its detail by name", () => {
  it("names the requester where the directory allows it, and writes the end as a date", async () => {
    const req = { id: "sess_q", status: "pending_approval", protocol: "vnc", requestedBy: "u_hugo", privilegedAccountId: "acc_scada", justification: "supervision", breakGlass: false, approvalRequired: true, expiresAt: "2026-12-11T16:30:00Z" };
    const { api, calls } = fakeApi({
      "GET /sessions": { body: { items: [req], page: 1, pageSize: 50, totalItems: 1 } },
      "GET /sessions/sess_q": { body: req },
      "GET /directory/users": { body: { users: [{ id: "u_hugo", displayName: "Hugo Lefèvre" }] } },
    });
    signedIn(api, <Sessions />);
    const item = await screen.findByRole("button", { name: "Afficher la demande de Hugo Lefèvre pour acc_scada" });
    expect(calls.some((call) => call.path === "/directory/users?ids=u_hugo")).toBe(true);
    fireEvent.click(item);
    const list = await screen.findByLabelText("Détails de la session");
    await waitFor(() => expect(list.textContent).toContain("Hugo Lefèvre"));
    expect(list.textContent).not.toContain("2026-12-11T16:30:00");
    const end = list.querySelector("time[datetime='2026-12-11T16:30:00Z']");
    expect(end?.textContent).toBe(new Date("2026-12-11T16:30:00Z").toLocaleString("fr"));
  });

  it("keeps the stable identifier when the directory does not answer", async () => {
    const req = { id: "sess_r", status: "pending_approval", protocol: "ssh", requestedBy: "u_nora", privilegedAccountId: "acc_1", justification: "patch", breakGlass: false, expiresAt: "2026-12-11T16:30:00Z" };
    const { api } = fakeApi({ "GET /sessions": { body: { items: [req], page: 1, pageSize: 50, totalItems: 1 } } });
    signedIn(api, <Sessions />);
    expect(await screen.findByRole("button", { name: "Afficher la demande de u_nora pour acc_1" })).toBeTruthy();
  });
});

describe("Session confirmation safety", () => {
  it("cancels an approval with Escape, restores focus, and sends no decision request", async () => {
    const req = { id: "sess_cancel", status: "pending_approval", protocol: "ssh", requestedBy: "bob", privilegedAccountId: "acc_1", justification: "incident", breakGlass: false, expiresAt: "2026-10-30T11:00:00Z" };
    const { api, calls } = fakeApi({ "GET /sessions": { body: { items: [req], page: 1, pageSize: 50, totalItems: 1 } } });
    signedIn(api, <Sessions />);
    const trigger = await screen.findByRole("button", { name: "Approuver la session sess_cancel" });
    trigger.focus();
    fireEvent.click(trigger);
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Annuler" }));
    fireEvent.keyDown(screen.getByRole("alertdialog"), { key: "Escape" });
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(calls.some((call) => call.method === "POST" && /approve|reject/.test(call.path))).toBe(false);
  });

  it("keeps a refused decision in the dialog and explains the Gateway response", async () => {
    const req = { id: "sess_forbidden", status: "pending_approval", protocol: "ssh", requestedBy: "bob", privilegedAccountId: "acc_1", justification: "incident", breakGlass: false, expiresAt: "2026-10-30T11:00:00Z" };
    const { api, calls } = fakeApi({
      "GET /sessions": { body: { items: [req], page: 1, pageSize: 50, totalItems: 1 } },
      "POST /sessions/sess_forbidden/approve": { status: 403, body: "forbidden" },
    });
    signedIn(api, <Sessions />);
    fireEvent.click(await screen.findByRole("button", { name: "Approuver la session sess_forbidden" }));
    fireEvent.click(screen.getByText("Confirmer l'approbation"));
    await waitFor(() => expect(screen.getAllByRole("alert").some((notice) => notice.textContent?.includes("403 — forbidden"))).toBe(true));
    expect(screen.getByRole("alertdialog")).toBeTruthy();
    expect(calls.some((call) => call.path === "/sessions/sess_forbidden/approve")).toBe(true);
  });

  it("requires explicit confirmation before terminating an active session", async () => {
    const session = { id: "sess_active", status: "active", protocol: "ssh", requestedBy: "alice", privilegedAccountId: "acc_1", justification: "maintenance", breakGlass: false, expiresAt: "2030-01-01T00:00:00Z" };
    const { api, calls } = fakeApi({
      "GET /sessions": { body: { items: [], page: 1, pageSize: 50, totalItems: 0 } },
      "GET /sessions/sess_active": { body: session },
      "DELETE /sessions/sess_active": { body: { ...session, status: "terminated" } },
    });
    signedIn(api, <Sessions />);
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "sess_active" } });
    fireEvent.click(screen.getByText("Afficher"));
    fireEvent.click(await screen.findByText("Mettre fin"));
    expect(screen.getByRole("alertdialog").textContent).toContain("révoquée sur le proxy");
    expect(calls.some((call) => call.method === "DELETE")).toBe(false);
    fireEvent.click(screen.getByText("Mettre fin à la session"));
    expect((await screen.findByRole("status")).textContent).toContain("sess_active terminée");
  });
});

describe("Approval with a ticket (ADR-0067)", () => {
  const account = { id: "acc_1", name: "prod db", username: "root", targetHost: "db:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-10-30T10:00:00Z", hostKeyFingerprint: "SHA256:k" };

  it("makes an account require approval, and says which accounts do", async () => {
    const { api, calls } = fakeApi({
      "GET /vault/accounts": { body: { items: [account, { ...account, id: "acc_2", name: "web", approvalRequired: true }], page: 1, pageSize: 20, totalItems: 2 } },
      "PUT /vault/accounts/acc_1/approval": { body: { approvalRequired: true } },
    });
    signedIn(api, <Accounts />);
    openAccountsTab();
    expect(await screen.findByText("Approbation requise")).toBeTruthy();
    expect(screen.getByText("Ne plus exiger l'approbation")).toBeTruthy(); // acc_2
    fireEvent.click(screen.getByText("Exiger l'approbation")); // acc_1
    expect((await screen.findByRole("status")).textContent).toContain("acc_1 : approbation requise");
    expect(calls.find((c) => c.method === "PUT")).toMatchObject({ path: "/vault/accounts/acc_1/approval", body: { approvalRequired: true } });
  });

  it("onboards an account that requires approval", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": { body: { items: [], page: 1, pageSize: 20, totalItems: 0 } }, "POST /vault/accounts": { status: 201, body: {} } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
    const form = await screen.findByRole("form", { name: "Enregistrer un compte" });
    fireEvent.click(screen.getByLabelText("Approbation requise : chaque session attend l'accord d'une autre personne, avec un ticket"));
    fireEvent.submit(form);
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/vault/accounts")).toBe(true));
    expect(calls.find((c) => c.method === "POST")!.body).toMatchObject({ approvalRequired: true });
  });

  it("asks for a session with its ticket, and says that it waits", async () => {
    const waiting = { id: "sess_9", status: "pending_approval", protocol: "ssh", requestedBy: "alice", privilegedAccountId: "acc_1", justification: "patch", breakGlass: false, approvalRequired: true, ticket: "CHG0001234", expiresAt: "2026-10-30T11:15:00Z" };
    const { api, calls } = fakeApi({ "GET /sessions": { body: { items: [], page: 1, pageSize: 20, totalItems: 0 } }, "POST /sessions": { status: 201, body: waiting } });
    signedIn(api, <Sessions />);
    fireEvent.click(screen.getByRole("button", { name: "Nouvelle demande" }));
    const form = await screen.findByRole("form", { name: "Demander une session" });
    // The dialog says what it is for, in words: never a translation key.
    expect(screen.getByRole("dialog").textContent).toContain("Demandez un accès privilégié à un compte cible autorisé.");
    expect(screen.getByRole("dialog").textContent).not.toMatch(/sessions\.live\./);
    // Maquette 07 : la fenêtre porte le titre une fois, le formulaire ne le répète pas.
    expect(screen.getByRole("dialog", { name: "Demander une session" })).toBeTruthy();
    expect(screen.getAllByText("Demander une session")).toHaveLength(1);
    expect(screen.queryByText("Nouvelle demande", { selector: "[role=dialog] *" })).toBeNull();
    const field = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
    field("Compte", "acc_1");
    field("Justification", "patch");
    field("Durée (minutes)", "45");
    field("Ticket (si le compte exige une approbation)", "CHG0001234");
    fireEvent.submit(form);
    expect((await screen.findByRole("status")).textContent).toContain("sess_9 en attente de l'approbation d'une autre personne");
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({ targetAccountId: "acc_1", justification: "patch", durationMinutes: 45, ticket: "CHG0001234", protocol: "ssh" });
  });

  it("widens the request dialog over the modal's width, and lays its form card flat (ADR-0167, family 33)", async () => {
    const { api } = fakeApi({ "GET /sessions": { body: { items: [], page: 1, pageSize: 20, totalItems: 0 } } });
    signedIn(api, <Sessions />);
    fireEvent.click(screen.getByRole("button", { name: "Nouvelle demande" }));
    await screen.findByRole("form", { name: "Demander une session" });
    // The dialog's own width came before the old `.request-access-dialog` rule and lost by order: `cn` now
    // drops it, so the two widths never meet on the element.
    const classes = screen.getByRole("dialog").className.split(/\s+/);
    expect(classes).toContain("w-[min(46rem,calc(100vw-2rem))]");
    expect(classes).not.toContain("w-[min(32rem,calc(100vw-2rem))]");
    expect(classes).toContain("[&_[data-slot=form]]:[box-shadow:none]");
  });

  it("shows the approver the ticket of a request, and which kind of request it is", async () => {
    const req = { id: "sess_9", status: "pending_approval", protocol: "ssh", requestedBy: "alice", privilegedAccountId: "acc_1", justification: "patch", breakGlass: false, approvalRequired: true, ticket: "CHG0001234", expiresAt: "2026-10-30T11:15:00Z" };
    const { api, calls } = fakeApi({ "GET /sessions": { body: { items: [req], page: 1, pageSize: 20, totalItems: 1 } }, "POST /sessions/sess_9/reject": { body: req } });
    signedIn(api, <Sessions />);
    expect((await screen.findByRole("region", { name: "Demandes à décider" })).getAttribute("data-slot")).toBe("sessions-live-queue");
    expect(await screen.findByText("CHG0001234")).toBeTruthy();
    expect(screen.getByText("Approbation")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Refuser la session sess_9" }));
    expect(screen.getByRole("alertdialog").textContent).toContain("CHG0001234");
    fireEvent.click(screen.getByText("Confirmer le refus"));
    expect((await screen.findByRole("status")).textContent).toContain("sess_9 refusée");
    expect(calls.some((c) => c.method === "POST" && c.path === "/sessions/sess_9/reject")).toBe(true);
  });
});

describe("Policies", () => {
  it("creates a policy with what the form says — the creator is the Gateway's business", async () => {
    const { api, calls } = fakeApi({ "POST /policies": { status: 201, body: {} } });
    signedIn(api, <PolicyForm />);
    expect((await screen.findByRole("form", { name: "Créer une politique" })).className.split(" ")).toEqual(expect.arrayContaining(surfaceClass.split(" ")));
    expect((screen.getByLabelText("Motif d’action") as HTMLInputElement).required).toBe(true);
    const field = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
    field("Nom", "dba-on-prod");
    field("Rôle", "dba");
    field("Motif de ressource", "vault:account:acc_1");
    field("Motif d’action", "session:create");
    fireEvent.click(screen.getByText("Créer"));
    expect((await screen.findByRole("status")).textContent).toContain("Politique dba-on-prod créée");
    expect(calls[0].body).toEqual({ name: "dba-on-prod", role: "dba", resourcePattern: "vault:account:acc_1", actionPattern: "session:create", effect: "allow" });
  });
});

describe("Graphical accounts and sessions (ADR-0071)", () => {
  const vnc = { id: "acc_v", name: "bureau", username: "ops", targetHost: "desk:5900", protocol: "vnc", rotationPolicy: "manual", createdAt: "2026-10-30T10:00:00Z" };
  const page = (items: unknown[]) => ({ body: { items, page: 1, pageSize: 20, totalItems: items.length } });
  const screenTicket = { ticket: "t".repeat(43), attachId: "a".repeat(32), protocol: "vnc", channel: "screen", expiresAt: "2030-01-01T00:00:00Z" };
  const session = { id: "sess_v", status: "active", protocol: "vnc", requestedBy: "alice", privilegedAccountId: "acc_v", justification: "patch", breakGlass: false, expiresAt: "2030-01-01T00:00:00Z" };

  it("onboards a VNC account with neither host key nor rotation, and sends its secret once", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([]), "POST /vault/accounts": { status: 201, body: {} } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
    const form = await screen.findByRole("form", { name: "Enregistrer un compte" });
    const field = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
    field("Protocole", "vnc");
    expect(screen.queryByLabelText("Rotation")).toBeNull();
    expect(screen.queryByPlaceholderText("ssh-ed25519 AAAA…")).toBeNull();
    field("Identifiant", "acc_v");
    field("Nom", "bureau");
    field("Cible (hôte:port)", "desk:5900");
    field("Utilisateur sur la cible", "ops");
    field("Secret initial", "pw");
    fireEvent.submit(form);
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    expect(calls.find((c) => c.method === "POST")!.body).toMatchObject({ protocol: "vnc", rotationPolicy: "manual", hostKey: "", reconciliationAccountId: "" });
    expect((screen.getByLabelText("Secret initial") as HTMLInputElement).value).toBe("");
  });

  it("pins a VNC account's certificate, offers no rotation, and says when it is not pinned", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([vnc]), "PUT /vault/accounts/acc_v/tls-pin": { body: {} } });
    signedIn(api, <Accounts />);
    openAccountsTab();
    expect(await screen.findByText("non épinglée")).toBeTruthy();
    expect(screen.queryByText("Renouveler le secret")).toBeNull();
    const prompt = vi.spyOn(window, "prompt").mockReturnValueOnce(" ab12 ").mockReturnValueOnce("desk.example");
    fireEvent.click(screen.getByText("Épingler le certificat TLS"));
    expect((await screen.findByRole("status")).textContent).toContain("Certificat TLS de acc_v épinglé");
    expect(calls.find((c) => c.method === "PUT")).toMatchObject({ path: "/vault/accounts/acc_v/tls-pin", body: { tlsCertificateSha256: "ab12", targetDomain: "desk.example" } });
    prompt.mockRestore();
  });

  it("changes nothing when the pin is cancelled at either question", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([vnc]) });
    signedIn(api, <Accounts />);
    openAccountsTab();
    await screen.findByText("non épinglée");
    const prompt = vi.spyOn(window, "prompt").mockReturnValueOnce(null).mockReturnValueOnce("ab12").mockReturnValueOnce(null);
    fireEvent.click(screen.getByText("Épingler le certificat TLS"));
    fireEvent.click(screen.getByText("Épingler le certificat TLS"));
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
    prompt.mockRestore();
  });

  it("shows a pinned certificate where an SSH account shows its host key", async () => {
    const { api } = fakeApi({ "GET /vault/accounts": page([{ ...vnc, tlsCertificateSha256: "ab".repeat(32), targetDomain: "desk.example" }]) });
    signedIn(api, <Accounts />);
    openAccountsTab();
    expect(await screen.findByText("ab".repeat(32))).toBeTruthy();
    expect(screen.getByText("Changer le certificat TLS")).toBeTruthy();
  });

  it("asks for a session in the protocol chosen, and offers the screen once it is active", async () => {
    const socketOpen = vi.fn(function () {
      return { close: vi.fn(), send: vi.fn(), readyState: 0 };
    });
    vi.stubGlobal("WebSocket", socketOpen);
    const { api, calls } = fakeApi({ "GET /sessions": page([]), "POST /sessions": { status: 201, body: session }, "POST /sessions/sess_v/connect": { body: { protocol: "vnc", attach: "/sessions/sess_v/screen", attachId: "a".repeat(32), expiresAt: "2030-01-01T00:00:00Z" } }, "POST /sessions/sess_v/attach-ticket": { body: screenTicket } });
    signedIn(api, <Sessions />);
    fireEvent.click(screen.getByRole("button", { name: "Nouvelle demande" }));
    const form = await screen.findByRole("form", { name: "Demander une session" });
    const field = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
    field("Compte", "acc_v");
    field("Protocole du compte", "vnc");
    field("Justification", "patch");
    fireEvent.submit(form);
    expect(await screen.findByRole("button", { name: "Saisir le secret Vault" })).toBeTruthy();
    expect(calls.some((call) => call.path.endsWith("/secret-injection-step-up"))).toBe(false);
    fireEvent.click(await screen.findByText("Ouvrir l'écran"));
    await waitFor(() => expect(socketOpen).toHaveBeenCalledOnce());
    expect(calls.find((c) => c.path === "/sessions")?.body).toMatchObject({ protocol: "vnc" });
    expect(socketOpen).toHaveBeenCalledWith(expect.stringMatching(/\/sessions\/sess_v\/screen$/), "openbastion.screen.v1");
    vi.unstubAllGlobals();
  });

  // A browser ignores Set-Cookie on a call made with credentials "omit": without this, no screen
  // ever attaches, and no test with a fake API would ever say so.
  it("lets the attach cookie land on connect, and on nothing else", async () => {
    vi.stubGlobal("WebSocket", vi.fn(function () {
      return { close: vi.fn(), send: vi.fn(), readyState: 0 };
    }));
    const { api, calls } = fakeApi({ "GET /sessions": page([]), "GET /sessions/sess_v": { body: session }, "POST /sessions/sess_v/connect": { body: { protocol: "vnc", attach: "/sessions/sess_v/screen", attachId: "a".repeat(32), expiresAt: "2030-01-01T00:00:00Z" } }, "POST /sessions/sess_v/attach-ticket": { body: screenTicket } });
    signedIn(api, <Sessions />);
    fireEvent.change(await screen.findByLabelText("Identifiant"), { target: { value: "sess_v" } });
    fireEvent.submit(screen.getByRole("form", { name: "Chercher une session" }));
    fireEvent.click(await screen.findByText("Ouvrir l'écran"));
    await waitFor(() => expect(calls.some((c) => c.path === "/sessions/sess_v/connect")).toBe(true));
    for (const call of calls) expect(call.credentials, call.path).toBe(/\/(connect|attach-ticket)$/.test(call.path) ? "same-origin" : "omit");
    vi.unstubAllGlobals();
  });

  // ADR-0201: the cookie alone opens nothing. The page asks for a one-use ticket, then opens the
  // socket and says it as its first message; a ticket of another attach opens no socket.
  it("says a one-use ticket as the screen's first message, and never one of another attach", async () => {
    const good = screenTicket;
    for (const [answer, said] of [[good, [JSON.stringify({ type: "attach", ticket: good.ticket })]], [{ ...good, attachId: "b".repeat(32) }, []], [{ ...good, channel: "terminal" }, []]] as const) {
      const sockets: { sent: unknown[]; onopen?: () => void; close: ReturnType<typeof vi.fn> }[] = [];
      vi.stubGlobal("WebSocket", vi.fn(function () {
        const sent: unknown[] = [];
        const socket = { sent, send: (data: unknown) => sent.push(data), close: vi.fn(), readyState: 1 };
        sockets.push(socket);
        return socket;
      }));
      const { api, calls } = fakeApi({ "GET /sessions": page([]), "GET /sessions/sess_v": { body: session }, "POST /sessions/sess_v/connect": { body: { protocol: "vnc", attach: "/sessions/sess_v/screen", attachId: "a".repeat(32), expiresAt: "2030-01-01T00:00:00Z" } }, "POST /sessions/sess_v/attach-ticket": { body: answer } });
      signedIn(api, <Sessions />);
      fireEvent.change(await screen.findByLabelText("Identifiant"), { target: { value: "sess_v" } });
      fireEvent.submit(screen.getByRole("form", { name: "Chercher une session" }));
      fireEvent.click(await screen.findByText("Ouvrir l'écran"));
      if (said.length) {
        await waitFor(() => expect(sockets).toHaveLength(1));
        expect(sockets[0].sent).toEqual([]);
        sockets[0].onopen?.();
        expect(sockets[0].sent).toEqual(said);
      } else {
        expect(await screen.findByRole("button", { name: "Se reconnecter" })).toBeTruthy();
        expect(sockets).toHaveLength(0);
      }
      expect(calls.find((c) => c.path === "/sessions/sess_v/attach-ticket")).toMatchObject({ credentials: "same-origin", body: { attachId: "a".repeat(32) } });
      cleanup();
    }
    vi.unstubAllGlobals();
  });

  it("says why a screen cannot be attached, and opens nothing", async () => {
    const socketOpen = vi.fn();
    vi.stubGlobal("WebSocket", socketOpen);
    const { api } = fakeApi({ "GET /sessions": page([]), "GET /sessions/sess_v": { body: session }, "POST /sessions/sess_v/connect": { status: 409, body: { message: "no_pinned_tls_certificate" } } });
    signedIn(api, <Sessions />);
    fireEvent.change(await screen.findByLabelText("Identifiant"), { target: { value: "sess_v" } });
    fireEvent.submit(screen.getByRole("form", { name: "Chercher une session" }));
    fireEvent.click(await screen.findByText("Ouvrir l'écran"));
    expect((await screen.findByRole("alert")).textContent).toContain("no_pinned_tls_certificate");
    expect(socketOpen).not.toHaveBeenCalled();
    vi.unstubAllGlobals();
  });

  // ADR-0088: an RDP session opens the same screen, attached the same way.
  it("offers the screen of an active RDP session", async () => {
    const socketOpen = vi.fn(function () {
      return { close: vi.fn(), send: vi.fn(), readyState: 0 };
    });
    vi.stubGlobal("WebSocket", socketOpen);
    const { api, calls } = fakeApi({ "GET /sessions": page([]), "POST /sessions": { status: 201, body: { ...session, protocol: "rdp" } }, "POST /sessions/sess_v/connect": { body: { protocol: "rdp", attach: "/sessions/sess_v/screen", attachId: "a".repeat(32), expiresAt: "2030-01-01T00:00:00Z" } }, "POST /sessions/sess_v/attach-ticket": { body: screenTicket } });
    signedIn(api, <Sessions />);
    fireEvent.click(screen.getByRole("button", { name: "Nouvelle demande" }));
    const form = await screen.findByRole("form", { name: "Demander une session" });
    const field = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
    field("Compte", "acc_r");
    field("Protocole du compte", "rdp");
    field("Justification", "patch");
    fireEvent.submit(form);
    fireEvent.click(await screen.findByText("Ouvrir l'écran"));
    await waitFor(() => expect(socketOpen).toHaveBeenCalledOnce());
    expect(document.querySelector('[data-slot="sessions-live-workspace"]')?.getAttribute("data-screen")).toBe("true");
    expect(calls.find((c) => c.path === "/sessions")?.body).toMatchObject({ protocol: "rdp" });
    vi.unstubAllGlobals();
  });

  it("offers no screen for an SSH session, nor one that is not active", async () => {
    const { api } = fakeApi({ "GET /sessions": page([]), "GET /sessions/sess_v": { body: { ...session, protocol: "ssh" } }, "GET /sessions/sess_w": { body: { ...session, status: "pending_approval" } } });
    signedIn(api, <Sessions />);
    const find = async (id: string) => {
      fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: id } });
      fireEvent.submit(screen.getByRole("form", { name: "Chercher une session" }));
      await screen.findByText(id === "sess_v" ? "ssh" : "En attente");
    };
    await screen.findByLabelText("Identifiant");
    await find("sess_v");
    expect(screen.queryByText("Ouvrir l'écran")).toBeNull();
    await find("sess_w");
    expect(screen.queryByText("Ouvrir l'écran")).toBeNull();
  });
});
