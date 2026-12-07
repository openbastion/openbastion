import { describe, expect, it, vi, type Mock } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { type AuthPost, CeremonyError, type Challenge, normalizeRecoveryCode, readChallenge, submitRecoveryCode } from "@openbastion/auth-ui";
import { SecondFactor } from "./SecondFactor";
import { fakeApi } from "../../test-helpers";

// ADR-0177 in the login: a recovery code ends a login in place of a lost factor, only when the
// server's challenge offers it, and never opens an enrollment.

const fakePost = (answer: unknown) =>
  vi.fn(async (_path: string, _body: Record<string, unknown>) => answer) as Mock<(path: string, body: Record<string, unknown>) => Promise<unknown>> & AuthPost;
const required = (factors: Challenge["factors"]): Challenge => ({ kind: "required", challenge: "ch", factors });

describe("a recovery code in the ceremonies", () => {
  it("is read only beside a factor the account holds, and never in an enrollment", () => {
    expect(readChallenge(401, { mfa: "required", challenge: "c", factors: ["totp", "recovery"] })?.factors).toEqual(["totp", "recovery"]);
    expect(readChallenge(401, { mfa: "required", challenge: "c", factors: ["recovery"] })).toBeNull();
    expect(readChallenge(401, { mfa: "enrollment_required", challenge: "c", factors: ["totp", "recovery"] })?.factors).toEqual(["totp"]);
  });

  it("is normalized as the server reads it: dashes, spaces and case do not count, O I L are 0 1 1", () => {
    expect(normalizeRecoveryCode("abcd-efgh-jkmn-pqrs")).toBe("ABCDEFGHJKMNPQRS");
    expect(normalizeRecoveryCode(" oiL0 1111 2222 3333 ")).toBe("0110111122223333");
    expect(normalizeRecoveryCode("ABCD-EFGH-JKMN-PQR")).toBeNull(); // fifteen
    expect(normalizeRecoveryCode("ABCD-EFGH-JKMN-PQRU")).toBeNull(); // U is not in the alphabet
    expect(normalizeRecoveryCode("ABCD-EFGH-JKMN-PQRS-T")).toBeNull();
  });

  it("is sent only on a challenge that offers it, normalized, to its own path", async () => {
    const post = fakePost({ accessToken: "t" });
    await expect(submitRecoveryCode(post, required(["totp"]), "ABCD-EFGH-JKMN-PQRS")).rejects.toEqual(new CeremonyError("factor-not-offered"));
    await expect(submitRecoveryCode(post, { kind: "enrollment_required", challenge: "ch", factors: ["totp", "recovery"] }, "ABCD-EFGH-JKMN-PQRS")).rejects.toEqual(new CeremonyError("factor-not-offered"));
    await expect(submitRecoveryCode(post, required(["totp", "recovery"]), "123456")).rejects.toEqual(new CeremonyError("bad-recovery-code"));
    expect(post).not.toHaveBeenCalled();
    await submitRecoveryCode(post, required(["webauthn", "recovery"]), "abcd efgh jkmn pqrs");
    expect(post.mock.calls).toEqual([["/auth/mfa/recovery/verify", { challenge: "ch", code: "ABCDEFGHJKMNPQRS" }]]);
  });
});

describe("a recovery code in the second factor's screen", () => {
  it("is offered only when the challenge lists it", () => {
    const { api } = fakeApi({});
    render(<SecondFactor api={api} challenge={required(["totp"])} onToken={vi.fn()} onCancel={vi.fn()} />);
    expect(screen.queryByText("Utiliser un code de récupération")).toBeNull();
  });

  it("ends the login, and the code leaves the field once sent", async () => {
    const { api, calls } = fakeApi({ "POST /auth/mfa/recovery/verify": { body: { accessToken: "rec-tok" } } });
    const onToken = vi.fn();
    render(<SecondFactor api={api} challenge={required(["webauthn", "recovery"])} onToken={onToken} onCancel={vi.fn()} />);
    fireEvent.click(screen.getByText("Utiliser un code de récupération"));
    expect(screen.queryByText("Utiliser ma clé de sécurité")).toBeNull();
    const field = screen.getByLabelText("Code de récupération") as HTMLInputElement;
    fireEvent.change(field, { target: { value: "abcd-efgh-jkmn-pqrs" } });
    fireEvent.click(screen.getByRole("button", { name: "Vérifier et continuer" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("rec-tok"));
    expect(field.value).toBe("");
    expect(calls).toEqual([expect.objectContaining({ method: "POST", path: "/auth/mfa/recovery/verify", body: { challenge: "ch", code: "ABCDEFGHJKMNPQRS" } })]);
  });

  it("says a malformed code without sending it, and goes back to the factor", async () => {
    const { api, calls } = fakeApi({});
    render(<SecondFactor api={api} challenge={required(["totp", "recovery"])} onToken={vi.fn()} onCancel={vi.fn()} />);
    fireEvent.click(screen.getByText("Utiliser un code de récupération"));
    fireEvent.change(screen.getByLabelText("Code de récupération"), { target: { value: "1234" } });
    fireEvent.click(screen.getByRole("button", { name: "Vérifier et continuer" }));
    expect(await screen.findByText(/seize caractères/)).toBeTruthy();
    expect(calls).toHaveLength(0);
    fireEvent.click(screen.getByText("Revenir à mon second facteur"));
    expect(screen.getByLabelText("Code de vérification")).toBeTruthy();
  });
});
