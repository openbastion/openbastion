import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { TakeoverControl } from "./TakeoverControl";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";

vi.mock("../screen/ScreenViewer", () => ({
  ScreenViewer: ({ attach, ticket }: { attach: string; ticket?: string }) => <div data-testid="takeover-screen" data-attach={attach} data-ticket={ticket} />,
}));

const session = {
  id: "sess_takeover", status: "active", protocol: "rdp", requestedBy: "user_requester",
  privilegedAccountId: "acc_prod", justification: "maintenance", breakGlass: false,
  createdAt: "2026-12-22T01:00:00Z", expiresAt: "2026-12-22T04:00:00Z",
};

function renderControl(api: Api) {
  return render(
    <SignedInContext.Provider value={{ api, who: { sub: "user_admin", username: "admin", roles: ["platform-admin"], exp: 9999999999 }, signOut: vi.fn() }}>
      <TakeoverControl session={session} />
    </SignedInContext.Provider>,
  );
}

describe("Admin UI — ADR-0206 takeover", () => {
  it("does not offer takeover to the requester", () => {
    const api = new Api(async () => new Response("{}", { status: 200 }));
    const { container } = render(
      <SignedInContext.Provider value={{ api, who: { sub: "user_requester", username: "requester", roles: [], exp: 9999999999 }, signOut: vi.fn() }}>
        <TakeoverControl session={session} />
      </SignedInContext.Provider>,
    );
    expect(container.querySelector(".takeover-control")).toBeNull();
  });

  it("requires step-up and submits a shared request for as long as the account allows", async () => {
    let body: unknown;
    const api = new Api(async (input, init) => {
      const method = init?.method ?? "GET";
      if (method === "POST" && input === "/sessions/sess_takeover/takeover-step-up") {
        return new Response(JSON.stringify({ challenge: "challenge-takeover", expires_in: 120, factors: ["totp"], max_duration_minutes: 5 }), { status: 200 });
      }
      if (method === "POST" && input === "/sessions/sess_takeover/takeover-requests") {
        body = JSON.parse(String(init?.body));
        return new Response(JSON.stringify({
          id: "tak_" + "a".repeat(32), sessionId: session.id, adminUserId: "user_admin",
          requesterUserId: "user_requester", accountId: "acc_prod", protocol: "rdp",
          mode: "shared", status: "pending_consent", consentMode: "explicit",
          justification: "Investigate production incident", ticketReference: "INC-206",
          durationMinutes: 5,
        }), { status: 201 });
      }
      if (method === "GET") return new Response(JSON.stringify({ request: null }), { status: 200 });
      return new Response("not found", { status: 404 });
    });
    renderControl(api);
    fireEvent.click(await screen.findByRole("button", { name: "Demander une prise en main" }));
    await screen.findByText("Le challenge MFA expire dans 120 secondes.");
    fireEvent.change(screen.getByLabelText("Justification obligatoire"), { target: { value: "Investigate production incident" } });
    fireEvent.change(screen.getByLabelText("Référence de ticket"), { target: { value: "INC-206" } });
    fireEvent.change(screen.getByLabelText("Code de vérification"), { target: { value: "123456" } });
    // ADR-0206: the account's maximum is proposed, and nothing above it can be sent.
    const duration = screen.getByLabelText("Durée en minutes (5 au plus pour ce compte)") as HTMLInputElement;
    const submit = screen.getByRole("button", { name: "Envoyer la demande de prise en main" }) as HTMLButtonElement;
    expect(duration.value).toBe("5");
    for (const refused of ["6", "0", "", "2.5"]) {
      fireEvent.change(duration, { target: { value: refused } });
      expect(submit.disabled).toBe(true);
    }
    fireEvent.change(duration, { target: { value: "5" } });
    fireEvent.click(submit);
    await waitFor(() => expect(body).toMatchObject({
      mode: "shared", justification: "Investigate production incident",
      ticketReference: "INC-206", durationMinutes: 5,
      mfaProof: { challenge: "challenge-takeover", factor: "totp", totp_code: "123456" },
    }));
    expect(await screen.findByText("Durée demandée : 5 min")).toBeTruthy();
  });

  it.each([0, 16, 2.5])("refuses a challenge that announces a maximum of %s minutes", async (max) => {
    const api = new Api(async (_input, init) => new Response(JSON.stringify(init?.method === "POST"
      ? { challenge: "challenge-takeover", expires_in: 120, factors: ["totp"], max_duration_minutes: max } : { request: null }), { status: 200 }));
    renderControl(api);
    fireEvent.click(await screen.findByRole("button", { name: "Demander une prise en main" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByLabelText("Code de vérification")).toBeNull();
  });

  it("starts only an approved request and keeps the proxy capability out of the browser", async () => {
    const request = {
      id: "tak_" + "b".repeat(32), sessionId: session.id, adminUserId: "user_admin",
      requesterUserId: "user_requester", accountId: "acc_prod", protocol: "rdp",
      mode: "exclusive", status: "approved", consentMode: "explicit",
      justification: "Investigate production incident", ticketReference: "INC-206",
      durationMinutes: 15,
    };
    const calls: string[] = [];
    const kept: string[] = [];
    const api = new Api(async (input, init) => {
      const method = init?.method ?? "GET";
      calls.push(`${method} ${input}`);
      if (init?.credentials !== "omit") kept.push(`${method} ${input}`);
      if (method === "GET") return new Response(JSON.stringify({ request }), { status: 200 });
      if (method === "POST" && input.endsWith("/attach")) return new Response(JSON.stringify({
        attach: `/sessions/${session.id}/takeover`, ticket: "app-ticket-" + "c".repeat(40),
        expiresAt: new Date(Date.now() + 10_000).toISOString(),
      }), { status: 201 });
      return new Response("not found", { status: 404 });
    });
    renderControl(api);
    fireEvent.click(await screen.findByRole("button", { name: "Se connecter à la session" }));
    const viewer = await screen.findByTestId("takeover-screen");
    expect(viewer.getAttribute("data-attach")).toBe(`/sessions/${session.id}/takeover`);
    expect(viewer.getAttribute("data-ticket")).toBe("app-ticket-" + "c".repeat(40));
    expect(calls.some((call) => call === `POST /sessions/${session.id}/takeover-requests/${request.id}/attach`)).toBe(true);
    expect(calls.join(" ")).not.toContain("proxy-ticket");
    // A browser drops the one-use cookie of a call made with credentials "omit": this call keeps it, alone.
    expect(kept).toEqual([`POST /sessions/${session.id}/takeover-requests/${request.id}/attach`]);
  });

  it.each([["rejected", "Statut : refusée"], ["ended", "Statut : terminée"], ["expired", "Statut : expirée"], ["revoked", "Statut : révoquée"]])(
    "says that a request is %s, and offers another one", async (status, said) => {
      const request = {
        id: "tak_" + "b".repeat(32), sessionId: session.id, adminUserId: "user_admin", requesterUserId: "user_requester",
        protocol: "rdp", mode: "shared", status, consentMode: "explicit", justification: "Investigate production incident",
        ticketReference: "INC-206", durationMinutes: 15,
      };
      renderControl(new Api(async (_input, init) => new Response(JSON.stringify(init?.method === "POST"
        ? { challenge: "challenge-takeover", expires_in: 120, factors: ["totp"] } : { request }), { status: 200 })));
      expect(await screen.findByText(said)).toBeTruthy();
      expect(screen.getByRole("button", { name: "Demander une prise en main" })).toBeTruthy();
      expect(screen.queryByRole("button", { name: "Se connecter à la session" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Restituer le contrôle" })).toBeNull();
      // The next request says nothing of the last one.
      fireEvent.click(screen.getByRole("button", { name: "Demander une prise en main" }));
      await screen.findByLabelText("Code de vérification");
      expect(screen.queryByText(said)).toBeNull();
    });
});
