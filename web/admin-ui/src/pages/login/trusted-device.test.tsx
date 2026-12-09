import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { SecondFactor } from "./SecondFactor";
import { fakeApi } from "../../test-helpers";

describe("trusted browser in the second-factor ceremony (ADR-0178)", () => {
  it("offers a bounded opt-in only on a non-strict login challenge and sends the name after TOTP", async () => {
    const { api, calls } = fakeApi({ "POST /auth/mfa/verify": { body: { accessToken: "trusted-token", expiresIn: 3600 } } });
    const onToken = vi.fn();
    render(<SecondFactor api={api} challenge={{ kind: "required", challenge: "mfa-challenge", factors: ["totp"], trustDeviceDays: 14 }} onToken={onToken} onCancel={vi.fn()} />);
    const checkbox = screen.getByRole("checkbox", { name: "Faire confiance à ce navigateur pendant 14 jours" });
    fireEvent.click(checkbox);
    const name = screen.getByLabelText("Nom de cet appareil (facultatif)");
    fireEvent.change(name, { target: { value: "Laptop du bureau" } });
    fireEvent.change(screen.getByLabelText("Code de vérification"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "Vérifier et continuer" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("trusted-token"));
    expect(calls[0]).toMatchObject({
      path: "/auth/mfa/verify",
      body: { challenge: "mfa-challenge", code: "123456", trustDevice: true, deviceName: "Laptop du bureau" },
    });
  });

  it("does not offer trust during enrollment or when the server does not advertise it", () => {
    const { api } = fakeApi({});
    const { rerender } = render(<SecondFactor api={api} challenge={{ kind: "enrollment_required", challenge: "enroll", factors: ["totp"], trustDeviceDays: 14 }} onToken={vi.fn()} onCancel={vi.fn()} />);
    expect(screen.queryByRole("checkbox")).toBeNull();
    rerender(<SecondFactor api={api} challenge={{ kind: "required", challenge: "strict", factors: ["webauthn"] }} onToken={vi.fn()} onCancel={vi.fn()} />);
    expect(screen.queryByRole("checkbox")).toBeNull();
  });
});
