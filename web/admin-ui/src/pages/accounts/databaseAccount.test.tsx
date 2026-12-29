import { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api, type Session } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { findingsFor } from "../audit/posture";
import { RecordedEntry } from "../audit/RecordedEntry";
import { SessionDetail } from "../sessions/SessionDetail";
import { Accounts } from "./Accounts";

const signedIn = (api: Api, node: ReactNode, sub = "alice") => render(<SignedInContext.Provider value={{ api, who: { sub, username: sub, roles: [], exp: 9999999999 }, signOut: () => {} }}>{node}</SignedInContext.Provider>);
const page = (items: unknown[]) => ({ body: { items, page: 1, pageSize: 20, totalItems: items.length } });
const account = { id: "acc_db", name: "sales", username: "app", targetHost: "db.example:5432", protocol: "postgresql", rotationPolicy: "manual", createdAt: "2026-12-26T10:00:00Z", databaseName: "sales", databaseMode: "read_only" as const };
const field = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("ADR-0237 a database account", () => {
  it.each([["postgresql", "63", /SCRAM-SHA-256/], ["mysql", "64", /SHOW VIEW/], ["redis", "9", /utilisateur ACL/], ["mongodb", "63", /base « admin »/], ["sqlserver", "128", /db_datareader/]])("is onboarded as %s with its database, and no host key nor rotation", async (protocol, longest, hint) => {
    const databaseName = protocol === "redis" ? "0" : "sales";
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([]), "POST /vault/accounts": { status: 201 } });
    signedIn(api, <Accounts />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 });
    fireEvent.click(await screen.findByRole("button", { name: "Enregistrer un compte" }));
    expect(screen.queryByLabelText("Base de données")).toBeNull();
    field("Protocole", protocol);
    expect(screen.getByLabelText("Base de données").getAttribute("maxlength")).toBe(longest);
    expect(screen.getByText(hint)).toBeTruthy();
    field("Identifiant", "acc_db"); field("Nom", "sales"); field("Utilisateur sur la cible", "app"); field("Cible (hôte:port)", "db.example:5432");
    field("Base de données", databaseName); field("Secret initial", "s");
    fireEvent.submit(screen.getByLabelText("Base de données").closest("form")!);
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    expect(calls.find((c) => c.method === "POST")!.body).toMatchObject({ protocol, databaseName, rotationPolicy: "manual", hostKey: "" });
  });

  it("becomes writable only after a confirmation that says where the real limit is", async () => {
    const { api, calls } = fakeApi({ "GET /vault/accounts": page([account]), "PUT /vault/accounts/acc_db/database-mode": { body: { databaseMode: "read_write" } } });
    signedIn(api, <Accounts />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 });
    fireEvent.click(await screen.findByRole("button", { name: "Permettre l'écriture" }));
    const dialog = within(await screen.findByRole("alertdialog"));
    expect(dialog.getByText(/la vraie limite est les droits du compte sur la base/)).toBeTruthy();
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
    fireEvent.click(dialog.getByRole("button", { name: "Permettre l'écriture" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")).toMatchObject({ path: "/vault/accounts/acc_db/database-mode", body: { databaseMode: "read_write" } }));
  });

  it.each(["postgresql", "mysql", "redis", "mongodb", "sqlserver"])("of %s is reported while no certificate is pinned", (protocol) => {
    const mine = { ...account, protocol };
    const t = ((key: string) => key) as never;
    expect(findingsFor([mine], 0, t)[0].reasons.map((r) => r.text)).toEqual(["security.reasons.tls"]);
    expect(findingsFor([{ ...mine, tlsCertificateSha256: "ab", targetDomain: "db.example" }], 0, t)).toEqual([]);
  });
});

describe("ADR-0237 a database session", () => {
  const session: Session = { id: "sess_1", status: "active", protocol: "postgresql", requestedBy: "alice", privilegedAccountId: "acc_db", justification: "j", breakGlass: false, createdAt: "2026-12-26T10:00:00Z", expiresAt: "2030-01-01T00:00:00Z" };

  it.each(["postgresql", "mysql", "redis", "mongodb", "sqlserver"])("of %s opens its workbench for its holder alone", (protocol) => {
    const open = vi.fn();
    const detail = (open: () => void) => <SessionDetail session={{ ...session, protocol }} onOpenScreen={vi.fn()} onOpenWorkbench={open} onOpenTerminal={vi.fn()} onTerminate={vi.fn()} />;
    const button = () => screen.getByRole("button", { name: "Ouvrir l'atelier" }) as HTMLButtonElement;
    const other = signedIn(fakeApi({}).api, detail(open), "bob");
    expect(button().disabled).toBe(true);
    other.unmount();
    signedIn(fakeApi({}).api, detail(open));
    fireEvent.click(button());
    expect(open).toHaveBeenCalledWith("sess_1");
    expect(screen.queryByRole("button", { name: "Ouvrir l'écran" })).toBeNull();
  });

  it("asks for a connection with the browser's cookie, and takes no answer of another session", async () => {
    const attach = { attach: "/sessions/sess_1/workbench", attachId: "a".repeat(32), channel: "workbench", protocol: "postgresql", expiresAt: "2026-12-26T10:00:00Z" };
    const calls: [string, RequestCredentials | undefined, unknown][] = [];
    const api = (first: object) => new Api(async (input, init) => {
      calls.push([String(input), init?.credentials, JSON.parse(String(init?.body))]);
      return new Response(JSON.stringify(String(input).endsWith("/connect") ? first : { attachId: attach.attachId, channel: "workbench", protocol: "postgresql", ticket: "t".repeat(43), expiresAt: new Date(Date.now() + 20_000).toISOString() }), { status: 200 });
    });
    await expect(api(attach).connectWorkbench("sess_1")).resolves.toEqual({ attach: attach.attach, ticket: "t".repeat(43) });
    expect(calls).toEqual([["/sessions/sess_1/connect", "same-origin", { transport: "workbench" }], ["/sessions/sess_1/attach-ticket", "same-origin", { attachId: attach.attachId }]]);
    calls.length = 0;
    await expect(api({ ...attach, attach: "/sessions/sess_2/workbench" }).connectWorkbench("sess_1")).rejects.toThrow();
    expect(calls).toHaveLength(1);
  });

  it("is read back as statements and outcomes, as text", () => {
    const { container } = render(<>
      <RecordedEntry entry={{ timestamp: "t", command: "SELECT '<b>x</b>'", kind: "statement", statement: 3 }} />
      <RecordedEntry entry={{ timestamp: "t", command: "", kind: "outcome", statement: 3, outcome: { state: "error", durationMs: 12, rows: 0, code: "42601" } }} />
      <RecordedEntry entry={{ timestamp: "t", command: "whoami" }} />
    </>);
    expect(container.textContent).toContain("Requête 3 : SELECT '<b>x</b>'");
    expect(container.textContent).toContain("Issue de la requête 3 : refusée par la base · 0 ligne(s) · 12 ms · 42601");
    expect(container.textContent).toContain("whoami");
    expect(container.querySelector("b")).toBeNull();
  });
});
