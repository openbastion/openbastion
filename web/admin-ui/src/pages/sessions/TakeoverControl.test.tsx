import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { TakeoverControl } from "./TakeoverControl";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";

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

  it("requires step-up and submits a 15-minute shared request", async () => {
    let body: unknown;
    const api = new Api(async (input, init) => {
      const method = init?.method ?? "GET";
      if (method === "POST" && input === "/sessions/sess_takeover/takeover-step-up") {
        return new Response(JSON.stringify({ challenge: "challenge-takeover", expires_in: 120, factors: ["totp"] }), { status: 200 });
      }
      if (method === "POST" && input === "/sessions/sess_takeover/takeover-requests") {
        body = JSON.parse(String(init?.body));
        return new Response(JSON.stringify({
          id: "tak_" + "a".repeat(32), sessionId: session.id, adminUserId: "user_admin",
          requesterUserId: "user_requester", accountId: "acc_prod", protocol: "rdp",
          mode: "shared", status: "pending_consent", consentMode: "explicit",
          justification: "Investigate production incident", ticketReference: "INC-206",
          durationMinutes: 15,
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
    fireEvent.click(screen.getByRole("button", { name: "Envoyer la demande de prise en main" }));
    await waitFor(() => expect(body).toMatchObject({
      mode: "shared", justification: "Investigate production incident",
      ticketReference: "INC-206", durationMinutes: 15,
      mfaProof: { challenge: "challenge-takeover", factor: "totp", totp_code: "123456" },
    }));
  });
});
