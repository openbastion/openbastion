import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { ShadowObservation } from "./ShadowObservation";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";

const session = {
  id: "sess_shadow", status: "active", protocol: "rdp", requestedBy: "user_requester",
  privilegedAccountId: "acc_prod", justification: "maintenance", breakGlass: false,
  createdAt: "2026-12-16T05:00:00Z", expiresAt: "2026-12-16T08:00:00Z",
};
const request = {
  id: "shd_" + "a".repeat(32), sessionId: session.id, observerUserId: "user_observer",
  requesterUserId: session.requestedBy, accountId: "acc_prod", protocol: "rdp", status: "pending_consent",
  consentMode: "explicit", justification: "Investigate production incident", ticketReference: "INC-205",
  durationMinutes: 30,
};

function renderObservation(api: Api, sub = "user_observer") {
  return render(
    <SignedInContext.Provider value={{ api, who: { sub, username: "operator", roles: ["ops"], exp: 9999999999 }, signOut: vi.fn() }}>
      <ShadowObservation session={session} />
    </SignedInContext.Provider>,
  );
}

describe("Admin UI — ADR-0205 Shadow observation", () => {
  it("requires step-up MFA and submits the request with the verified factor proof", async () => {
    let currentReads = 0;
    let createBody: unknown;
    const api = new Api(async (input, init) => {
      const method = init?.method ?? "GET";
      if (method === "POST" && input === "/sessions/sess_shadow/shadow-step-up") return new Response(JSON.stringify({ challenge: "challenge-one", expires_in: 120, factors: ["totp"] }), { status: 200 });
      if (method === "POST" && input === "/sessions/sess_shadow/shadow-requests") { createBody = JSON.parse(String(init?.body)); return new Response(JSON.stringify(request), { status: 201 }); }
      if (method === "GET" && input === "/sessions/sess_shadow/shadow-availability") return new Response(JSON.stringify({ available: true }), { status: 200 });
      if (method === "GET" && input === "/sessions/sess_shadow/shadow-requests") return new Response(JSON.stringify({ request: currentReads++ === 0 ? null : request }), { status: 200 });
      return new Response("not found", { status: 404 });
    });
    renderObservation(api);
    await waitFor(() => expect(currentReads).toBe(1));
    fireEvent.click(screen.getByRole("button", { name: "Demander une observation" }));
    await screen.findByText("Le challenge MFA expire dans 120 secondes.");
    fireEvent.change(screen.getByLabelText("Justification obligatoire"), { target: { value: "Investigate production incident" } });
    fireEvent.change(screen.getByLabelText("Référence de ticket"), { target: { value: "INC-205" } });
    fireEvent.change(screen.getByLabelText("Code de vérification"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "Envoyer la demande d'observation" }));
    await screen.findByText("En attente du demandeur");
    expect(createBody).toMatchObject({
      justification: "Investigate production incident", ticketReference: "INC-205", durationMinutes: 30,
      mfaProof: { challenge: "challenge-one", factor: "totp", totp_code: "123456" },
    });
  });

  it("does not offer the request action until the Broker confirms availability", async () => {
    const { api } = fakeApi({
      "GET /sessions/sess_shadow/shadow-availability": { body: { available: false } },
      "GET /sessions/sess_shadow/shadow-requests": { body: { request: null } },
    });
    renderObservation(api);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Demander une observation" })).toBeNull());
  });

  it("never offers self-observation to the requester", () => {
    const { api } = fakeApi({});
    const { container } = renderObservation(api, session.requestedBy);
    expect(container.querySelector('[aria-labelledby^="shadow-observation-"]')).toBeNull();
  });

  it("loads an approved request and attaches with same-origin cookie credentials", async () => {
    const approved = { ...request, status: "approved" };
    const { api, calls } = fakeApi({
      "GET /sessions/sess_shadow/shadow-availability": { body: { available: true } },
      "GET /sessions/sess_shadow/shadow-requests": { body: { request: approved } },
      "POST /sessions/sess_shadow/shadow-attach-ticket": { body: { ticket: "t".repeat(48), expiresAt: "2026-12-16T05:30:00Z" } },
    });
    class IdleWebSocket {
      binaryType = ""; onopen: ((event: Event) => void) | null = null; onmessage: ((event: MessageEvent) => void) | null = null;
      onclose: ((event: CloseEvent) => void) | null = null; onerror: ((event: Event) => void) | null = null;
      send = vi.fn(); close = vi.fn(); constructor(_url: string, _protocol: string) {}
    }
    vi.stubGlobal("WebSocket", IdleWebSocket);
    const { container } = renderObservation(api);
    await screen.findByText("Demande approuvée");
    // The selector the self-observation test relies on does find the section when it is rendered.
    expect(container.querySelector('[aria-labelledby^="shadow-observation-"]')).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Ouvrir l'observation" }));
    await waitFor(() => expect(calls.some((call) => call.path.endsWith("/shadow-attach-ticket"))).toBe(true));
    const attach = calls.find((call) => call.path.endsWith("/shadow-attach-ticket"));
    expect(attach?.credentials).toBe("same-origin");
    expect(screen.getByLabelText("Image de la session observée, sans interaction")).toBeTruthy();
    vi.unstubAllGlobals();
  });
});
