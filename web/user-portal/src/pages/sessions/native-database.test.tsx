import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { Api } from "../../shared/api";
import { text } from "../../shared/text";
import { ScreenWorkspaceProvider } from "../../app/ScreenWorkspace";
import { SessionDetail } from "./SessionDetail";

// ADR-0139: the page of a database session gives the ticket of the person's own client.

const session = { id: "sess_1", status: "active", protocol: "postgresql", requestedBy: "alice", privilegedAccountId: "acc_db", justification: "j", breakGlass: false, createdAt: "2026-12-26T10:00:00Z", expiresAt: "2030-01-01T00:00:00Z" };
const ticket = { protocol: "postgresql", proxyEndpoint: "bastion.example.org:5433", ticket: "T".repeat(43), expiresAt: "2029-01-01T00:00:00Z", databaseUser: "app", databaseName: "shop" };

afterEach(cleanup);

function show(own: object, connect: { status?: number; body: unknown } = { body: ticket }) {
  const posted: { path: string; body: unknown; credentials?: RequestCredentials }[] = [];
  const api = new Api(async (input, init) => {
    if (init?.method === "POST") {
      posted.push({ path: input, body: JSON.parse(String(init.body)), credentials: init.credentials });
      return new Response(typeof connect.body === "string" ? connect.body : JSON.stringify(connect.body), { status: connect.status ?? 200 });
    }
    return new Response(JSON.stringify(input.startsWith("/sessions/") ? own : { events: [], next: "" }), { status: 200 });
  });
  render(
    <MemoryRouter initialEntries={["/sessions/sess_1"]}>
      <ScreenWorkspaceProvider api={api}>
        <Routes><Route path="/sessions/:sessionId" element={<SessionDetail api={api} requester="alice" accountNames={new Map()} onSignOut={() => undefined} onBack={() => undefined} onSessions={() => undefined} />} /></Routes>
      </ScreenWorkspaceProvider>
    </MemoryRouter>,
  );
  return posted;
}
const labels = () => text.workbench.native;

describe("a database session, with the person's own client", () => {
  it("asks for its ticket on a click, by name, and without a cookie", async () => {
    const posted = show(session);
    fireEvent.click(await screen.findByRole("button", { name: labels().open }));
    expect((await screen.findByTestId("native-ticket")).textContent).toBe(ticket.ticket);
    expect(posted).toEqual([{ path: "/sessions/sess_1/connect", body: { transport: "native" }, credentials: "omit" }]);
  });

  it("offers it for Redis too", async () => {
    show({ ...session, protocol: "redis" }, { body: { ...ticket, protocol: "redis", databaseName: "0" } });
    fireEvent.click(await screen.findByRole("button", { name: labels().open }));
    await screen.findByText("redis-cli --tls -h bastion.example.org -p 5433 --sni bastion.example.org --user app --askpass");
    screen.getByText(labels().engines.redis.certificate);
  });

  it("offers it for MySQL and MariaDB too", async () => {
    show({ ...session, protocol: "mysql" }, { body: { ...ticket, protocol: "mysql", databaseName: "shop" } });
    fireEvent.click(await screen.findByRole("button", { name: labels().open }));
    await screen.findByText("mysql --host=bastion.example.org --port=5433 --user=app --database=shop --ssl-mode=VERIFY_IDENTITY --password");
    screen.getByText(labels().engines.mysql.certificate);
  });

  it("offers it for MongoDB too", async () => {
    show({ ...session, protocol: "mongodb" }, { body: { ...ticket, protocol: "mongodb", databaseName: "shop" } });
    fireEvent.click(await screen.findByRole("button", { name: labels().open }));
    await screen.findByText('mongosh "mongodb://bastion.example.org:5433/shop?tls=true&maxPoolSize=1" --username=app --authenticationMechanism=PLAIN');
    screen.getByText(labels().engines.mongodb.certificate);
  });

  it("offers it for SQL Server too", async () => {
    show({ ...session, protocol: "sqlserver" }, { body: { ...ticket, protocol: "sqlserver", databaseName: "shop" } });
    fireEvent.click(await screen.findByRole("button", { name: labels().open }));
    await screen.findByText('sqlcmd -S "tcp:bastion.example.org,5433" -U app -d shop -N');
    screen.getByText(labels().engines.sqlserver.certificate);
  });

  it("says that the installation takes no such client", async () => {
    show(session, { status: 409, body: "native database clients are not served by the platform" });
    fireEvent.click(await screen.findByRole("button", { name: labels().open }));
    await screen.findByText(labels().disabled);
  });

  it("offers it for no other engine, nor for a session that is over", async () => {
    for (const other of [{ ...session, protocol: "ssh" }, { ...session, status: "terminated" }]) {
      show(other);
      await screen.findByText(text.sessionDetail.recording);
      expect(screen.queryByRole("button", { name: labels().open })).toBeNull();
      cleanup();
    }
  });
});
