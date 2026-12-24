import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { Api } from "../../shared/api";
import { Login } from "./Login";

// The holder of an account chooses their password from the portal too (ADR-0229): the form is the
// one of @openbastion/auth-ui, the refusals are said in the portal's words.

function activate(status: number, body = "") {
  const sent: unknown[] = [];
  const api = new Api(async (input, init) => {
    if (input !== "/auth/activate") return new Response("not found", { status: 404 });
    sent.push(JSON.parse(String(init?.body)));
    return new Response(status === 204 ? null : body, { status });
  });
  const onToken = vi.fn();
  render(<Login api={api} onToken={onToken} />);
  fireEvent.click(screen.getByRole("button", { name: "J’ai un code d’activation" }));
  for (const [label, value] of [["Identifiant", "alice"], ["Code d’activation", "abcd"], ["Nouveau mot de passe", "une phrase longue"], ["Confirmer le mot de passe", "une phrase longue"]]) {
    fireEvent.change(screen.getByLabelText(label), { target: { value } });
  }
  fireEvent.click(screen.getByRole("button", { name: "Enregistrer le mot de passe" }));
  return { sent, onToken };
}

describe("portal — activation of an account (ADR-0229)", () => {
  it("keeps the password, then asks to sign in", async () => {
    const { sent, onToken } = activate(204);
    expect(await screen.findByText("Mot de passe enregistré. Connectez-vous.")).toBeTruthy();
    expect(sent).toEqual([{ username: "alice", code: "abcd", password: "une phrase longue" }]);
    expect(onToken).not.toHaveBeenCalled();
  });

  it.each([[401, "activation_refused", /^Code refusé/], [400, "a password is", /^Mot de passe refusé/], [429, "", /^Trop de tentatives/], [503, "", /ne répond pas/]] as const)("says a %i in its own words", async (status, body, words) => {
    activate(status, body);
    expect(await screen.findByText(words)).toBeTruthy();
    expect(screen.queryByText(body || "—")).toBeNull();
  });
});
