import { describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { SignedInContext } from "../../shared/session";
import { Api, Session, isSessionParty, sessionHolder } from "../../shared/api";
import { fakeApi } from "../../test-helpers";
import { Accounts } from "../accounts/Accounts";
import { ApprovalCards } from "../accounts/ApprovalCards";
import { Overview } from "../overview/Overview";
import { AccountTable } from "../accounts/AccountTable";
import { ResourceTable } from "../accounts/ResourceTable";
import { ActiveSessions } from "./ActiveSessions";
import { BreakGlassReviews } from "./BreakGlassReviews";
import { PendingRequests } from "./PendingRequests";
import { SessionDetail } from "./SessionDetail";
import { SessionHistory } from "./SessionHistory";
import { SessionInspectionDrawer } from "./SessionInspectionDrawer";
import { Sessions } from "./Sessions";
import { ShadowObservation } from "./ShadowObservation";
import { TakeoverControl } from "./TakeoverControl";

// A session user_admin opened for user_dylan (ADR-0207): user_dylan alone uses it, either may end
// it, neither approves it. The Broker rules; the page offers what it would grant.

const session = (over: Partial<Session> = {}): Session => ({
  id: "sess_7", status: "active", protocol: "rdp", requestedBy: "user_admin", onBehalfOf: "user_dylan", privilegedAccountId: "acc_1",
  justification: "vendor visit", breakGlass: false, createdAt: "2026-12-24T08:00:00Z", expiresAt: "2030-01-01T00:00:00Z", ...over,
});

const available = {
  "GET /sessions/sess_7/shadow-availability": { body: { available: true } },
  "GET /sessions/sess_7/shadow-requests": { body: { request: null } },
  "GET /sessions/sess_7/takeover-requests": { body: { request: null } },
};

function as(sub: string, api: Api, children: React.ReactNode) {
  const who = { sub, username: sub, roles: ["ops"], exp: 9999999999 };
  return render(<SignedInContext.Provider value={{ api, who, signOut: () => {} }}>{children}</SignedInContext.Provider>);
}

const detail = (s: Session) => <SessionDetail session={s} onOpenScreen={vi.fn()} onOpenWorkbench={vi.fn()} onOpenTerminal={vi.fn()} onConnectSsh={vi.fn()} onTerminate={vi.fn()} />;

describe("a session opened for somebody else", () => {
  it("names its holder and its parties", () => {
    expect(sessionHolder(session())).toBe("user_dylan");
    expect(sessionHolder(session({ onBehalfOf: undefined }))).toBe("user_admin");
    expect(["user_admin", "user_dylan", "user_bob", "", undefined].map((id) => isSessionParty(session(), id))).toEqual([true, true, false, false, false]);
    expect(isSessionParty(session({ onBehalfOf: undefined }), undefined)).toBe(false);
  });

  it("gives the screen and the SSH ticket to the holder, not to whoever opened it", () => {
    const open = () => screen.getByRole("button", { name: "Ouvrir l'écran" }) as HTMLButtonElement;
    const { unmount } = as("user_admin", fakeApi(available).api, detail(session()));
    expect(open().disabled).toBe(true);
    expect(screen.getByText("Pour").nextElementSibling?.textContent).toBe("user_dylan");
    unmount();
    const other = as("user_dylan", fakeApi(available).api, detail(session()));
    expect(open().disabled).toBe(false);
    other.unmount();
    const ssh = as("user_admin", fakeApi({}).api, detail(session({ protocol: "ssh" })));
    expect(screen.queryByRole("button", { name: "Se connecter en SSH" })).toBeNull();
    ssh.unmount();
    as("user_dylan", fakeApi({}).api, detail(session({ protocol: "ssh" })));
    expect(screen.getByRole("button", { name: "Se connecter en SSH" })).toBeTruthy();
  });

  it("offers to watch it and to take it over to whoever opened it, not to its holder", async () => {
    for (const [control, name] of [[<ShadowObservation session={session()} />, "Demander une observation"], [<TakeoverControl session={session()} />, "Demander une prise en main"]] as const) {
      const asked = fakeApi(available);
      const holder = as("user_dylan", asked.api, control);
      expect(holder.container.innerHTML).toBe("");
      expect(asked.calls).toEqual([]);
      holder.unmount();
      const admin = as("user_admin", fakeApi(available).api, control);
      expect(await screen.findByRole("button", { name })).toBeTruthy();
      admin.unmount();
    }
    // The person watched is the holder: a request that names them is the one shown.
    const waiting = {
      id: "shd_" + "a".repeat(32), sessionId: "sess_7", observerUserId: "user_admin", requesterUserId: "user_dylan", accountId: "acc_1", protocol: "rdp",
      status: "pending_consent", consentMode: "explicit", justification: "Investigate an incident", ticketReference: "INC-205", durationMinutes: 30,
    };
    as("user_admin", fakeApi({ ...available, "GET /sessions/sess_7/shadow-requests": { body: { request: waiting } } }).api, <ShadowObservation session={session()} />);
    expect(await screen.findByText("En attente du demandeur")).toBeTruthy();
  });

  it("shows neither of them a decision on the request", async () => {
    const waiting = session({ status: "pending_approval", approvalRequired: true });
    for (const [sub, why] of [["user_admin", /Vous avez fait cette demande/], ["user_dylan", /Cette session vous est destinée/]] as const) {
      const { api } = fakeApi({ "GET /sessions": { body: { items: [waiting], page: 1, pageSize: 20, totalItems: 1 } } });
      const { unmount } = as(sub, api, <Sessions />);
      expect(await screen.findByText(why)).toBeTruthy();
      expect(screen.queryByRole("button", { name: "Approuver la session sess_7" })).toBeNull();
      unmount();
      // The same on the privileged access screen.
      const table = render(<PendingRequests pending={{ items: [waiting], page: 1, pageSize: 20, totalItems: 1 }} currentUserId={sub} onApprove={vi.fn()} onReject={vi.fn()} />);
      expect(screen.getByText(why)).toBeTruthy();
      expect(screen.queryByRole("button", { name: /Approuver/ })).toBeNull();
      table.unmount();
    }
  });

  it("lets either of them end it from the list, and nobody else without the right", async () => {
    for (const [sub, may] of [["user_admin", true], ["user_dylan", true], ["user_bob", false]] as const) {
      const { api } = fakeApi({
        "GET /sessions": { body: { items: [], page: 1, pageSize: 50, totalItems: 0 } },
        "GET /sessions/search": { body: { sessions: [session()], next: "" } },
      });
      const { unmount } = as(sub, api, <CapabilitiesContext.Provider value={capabilitiesFrom("ready", {})}><Sessions /></CapabilitiesContext.Provider>);
      expect((await screen.findByRole("checkbox", { name: /sess_7/ }) as HTMLInputElement).disabled).toBe(!may);
      unmount();
    }
    for (const [sub, may] of [["user_admin", true], ["user_dylan", true], ["user_bob", false]] as const) {
      const { unmount } = as(sub, fakeApi({}).api, <CapabilitiesContext.Provider value={capabilitiesFrom("ready", {})}>{detail(session({ protocol: "ssh" }))}</CapabilitiesContext.Provider>);
      const end = screen.queryByRole("button", { name: /^Mettre fin/ }) as HTMLButtonElement | null;
      expect(Boolean(end && !end.disabled)).toBe(may);
      unmount();
    }
  });

  it("carries its badge and its holder's name wherever it is listed", async () => {
    const names = { "GET /directory/users": { body: { users: [{ id: "user_dylan", displayName: "Dylan" }] } } };
    const said = (scope: HTMLElement) => within(scope).getByText("Ouverte par un administrateur").parentElement?.textContent;
    const found = { "GET /sessions/search": { body: { sessions: [session()], next: "" } }, ...names };
    const active = as("user_bob", fakeApi(found).api, <ActiveSessions />);
    await waitFor(() => expect(said(active.container)).toContain("pour Dylan"));
    active.unmount();
    const history = as("user_bob", fakeApi(found).api, <SessionHistory />);
    await waitFor(() => expect(said(history.container)).toContain("pour user_dylan"));
    history.unmount();
    const drawer = as("user_bob", fakeApi({ "GET /sessions/sess_7": { body: session() }, ...names }).api, (
      <SessionInspectionDrawer sessionId="sess_7" onClose={vi.fn()} onOpenScreen={vi.fn()} onOpenWorkbench={vi.fn()} onOpenTerminal={vi.fn()} onTerminate={vi.fn()} onConflict={vi.fn()} onOpenRecording={vi.fn()} onOpenAlerts={vi.fn()} onOpenReviews={vi.fn()} />
    ));
    await waitFor(() => expect(said(document.body)).toContain("pour Dylan"));
    drawer.unmount();
  });

  it("names both people to who decides", async () => {
    const waiting = session({ status: "pending_approval", approvalRequired: true });
    as("user_bob", fakeApi({ "GET /sessions": { body: { items: [waiting], page: 1, pageSize: 20, totalItems: 1 } } }).api, <Sessions />);
    fireEvent.click(await screen.findByRole("button", { name: "Approuver la session sess_7" }));
    expect(screen.getByRole("alertdialog").textContent).toContain("user_admin (session destinée à user_dylan)");
    // In the queue, and above the detail.
    expect(screen.getAllByText("Ouverte par un administrateur")).toHaveLength(2);
    cleanup();
    // The privileged access screen decides too.
    as("user_bob", fakeApi({ "GET /sessions": { body: { items: [waiting], page: 1, pageSize: 100, totalItems: 1 } } }).api, <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { "sessions.approve": true })}><Accounts /></CapabilitiesContext.Provider>);
    fireEvent.click(await screen.findByRole("button", { name: "Approuver la session sess_7" }));
    expect(screen.getByRole("alertdialog").textContent).toContain("user_admin (session destinée à user_dylan)");
    cleanup();
    for (const summary of [<ApprovalCards key="cards" sessions={[waiting]} onOpen={vi.fn()} />, <Overview key="overview" />]) {
      as("user_bob", fakeApi({ "GET /sessions": { body: { items: [waiting], page: 1, pageSize: 100, totalItems: 1 } } }).api, summary);
      expect((await screen.findByText("Ouverte par un administrateur")).parentElement?.textContent).toContain("pour user_dylan");
      cleanup();
    }
  });

  it("opens the request form to who may only ask for somebody else", async () => {
    const account = { id: "acc_1", name: "db", username: "root", targetHost: "db:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-10-30T10:00:00Z" };
    const pages = [
      [<Sessions />, "Nouvelle demande"],
      [<ResourceTable accounts={[account]} onOpen={vi.fn()} onRequest={vi.fn()} />, "Demander une session"],
      [<AccountTable accounts={[account]} actions={{} as never} />, "Demander une session"],
    ] as const;
    for (const [page, name] of pages) {
      for (const may of [true, false]) {
        const { api } = fakeApi({ "GET /sessions": { body: { items: [], page: 1, pageSize: 20, totalItems: 0 } } });
        const { unmount } = as("user_admin", api, <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { "sessions.createOnBehalf": may })}>{page}</CapabilitiesContext.Provider>);
        expect((await screen.findByRole("button", { name }) as HTMLButtonElement).disabled).toBe(!may);
        unmount();
      }
    }
  });

  it("does not offer its holder the review of its use", async () => {
    const ended = session({ status: "terminated", breakGlass: true, decidedBy: "user_boss" });
    const due = { "GET /sessions?status=breakglass_review": { body: { items: [ended], page: 1, pageSize: 20, totalItems: 1 } } };
    for (const [sub, offered] of [["user_dylan", false], ["user_bob", true]] as const) {
      const { api } = fakeApi(due);
      const { unmount } = as(sub, api, <BreakGlassReviews />);
      await waitFor(() => expect(screen.queryByText("sess_7")).toBeTruthy());
      expect(screen.queryAllByRole("button", { name: /sess_7/ }).length > 0).toBe(offered);
      unmount();
    }
  });
});
