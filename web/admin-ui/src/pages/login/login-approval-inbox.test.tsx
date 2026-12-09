import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { LoginApprovalInbox } from "@openbastion/auth-ui";
import { fakeApi } from "../../test-helpers";

const text = {
  title: "A sign-in is waiting for your approval",
  description: (application: string, address: string) => application + " " + address,
  numberLabel: "Number shown on the other device",
  numberHint: "Two digits",
  approve: "Approve",
  deny: "Deny",
  unavailable: "Unavailable",
  approved: "Approved",
  denied: "Denied",
};

const request = {
  id: "la_123456789012345678901234",
  requestedAt: "2026-12-08T10:00:00Z",
  expiresAt: "2099-12-08T10:02:00Z",
  application: "user" as const,
  sourceAddress: "192.0.2.10",
};

describe("login approval inbox (ADR-0179)", () => {
  it("shows a same-account request and sends the number-matched approval", async () => {
    const responses = {
      "GET /auth/me/login-approvals": { body: { items: [request] } },
    };
    const { api, calls } = fakeApi(responses);
    render(<LoginApprovalInbox api={api} text={text} />);
    expect(await screen.findByText("User Portal 192.0.2.10")).toBeTruthy();
    fireEvent.change(screen.getByLabelText(text.numberLabel), { target: { value: "42" } });
    fireEvent.click(screen.getByRole("button", { name: text.approve }));
    await waitFor(() => expect(calls.some((call) => call.path.endsWith(request.id) && (call.body as Record<string, unknown> | undefined)?.decision === "approve" && (call.body as Record<string, unknown> | undefined)?.number === "42")).toBe(true));
  });

  it("does not submit an approval without exactly two digits", async () => {
    const { api, calls } = fakeApi({ "GET /auth/me/login-approvals": { body: { items: [request] } } });
    render(<LoginApprovalInbox api={api} text={text} />);
    await screen.findByText("User Portal 192.0.2.10");
    expect((screen.getByRole("button", { name: text.approve }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByLabelText(text.numberLabel), { target: { value: "4" } });
    expect(calls.some((call) => call.path.includes("login-approvals/") && call.method === "POST")).toBe(false);
  });
});
