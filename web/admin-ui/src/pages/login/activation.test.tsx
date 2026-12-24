import { describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Api } from "../../shared/api";
import { fakeApi } from "../../test-helpers";
import { Login } from "./Login";

// The holder of an account chooses their password with an administrator's code (ADR-0229), on the
// sign-in page of @openbastion/auth-ui.

const password = "une phrase assez longue";
const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });

function open(api: Api, onToken = vi.fn()) {
  render(<Login api={api} onToken={onToken} navigate={vi.fn()} />);
  click("J’ai un code d’activation");
  return onToken;
}
function fill(chosen = password) {
  type("Utilisateur", " alice ");
  type("Code d’activation", " abcd-2345 ");
  type("Nouveau mot de passe", chosen);
  type("Confirmer le mot de passe", chosen);
}

describe("activation of an account (ADR-0229)", () => {
  it("sends the code and the password once, then asks to sign in with a local account", async () => {
    const { api, calls } = fakeApi({ "GET /auth/ldap": { body: { enabled: true, directories: [{ id: "corp", label: "Annuaire Corp" }] } }, "POST /auth/activate": { status: 204 }, "POST /auth/login": { body: { accessToken: "tok" } } });
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    await screen.findByText("Annuaire Corp");
    click("J’ai un code d’activation");
    fill();
    click("Enregistrer le mot de passe");
    expect((await screen.findByText("Mot de passe enregistré. Connectez-vous."))).toBeTruthy();
    expect(calls.filter((c) => c.method === "POST").map((c) => [c.path, c.body])).toEqual([["/auth/activate", { username: "alice", code: "abcd-2345", password }]]);
    expect((screen.getByLabelText("Mot de passe") as HTMLInputElement).value).toBe("");
    type("Mot de passe", password);
    click("Se connecter");
    await waitFor(() => expect(calls.at(-1)).toMatchObject({ path: "/auth/login", body: { username: "alice", password } }));
  });

  it("asks for the same password twice", () => {
    const { api, calls } = fakeApi({});
    open(api);
    fill();
    type("Confirmer le mot de passe", "autre chose");
    expect(screen.getByText("Les deux mots de passe sont différents.")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Enregistrer le mot de passe" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.submit(screen.getByRole("form", { name: "Choisir votre mot de passe" }));
    expect(calls.some((c) => c.path === "/auth/activate")).toBe(false);
  });

  it("says a refused code and a refused password, keeps neither, and gives no token", async () => {
    for (const [status, body, words] of [[401, "activation_refused", /Code refusé/], [400, "a password is…", /Mot de passe refusé : 12 caractères/]] as const) {
      const { api } = fakeApi({ "POST /auth/activate": { status, body } });
      const onToken = open(api);
      fill();
      click("Enregistrer le mot de passe");
      expect(await screen.findByText(words)).toBeTruthy();
      for (const label of ["Code d’activation", "Nouveau mot de passe", "Confirmer le mot de passe"]) expect((screen.getByLabelText(label) as HTMLInputElement).value).toBe("");
      expect(onToken).not.toHaveBeenCalled();
      click("Retour à la connexion");
      expect(screen.queryByText(words)).toBeNull();
      expect(screen.getByRole("button", { name: "Continuer" })).toBeTruthy();
      cleanup();
    }
  });

  it("waits as long as the server says", async () => {
    open(new Api(async (input) => input === "/auth/activate" ? new Response("slow down", { status: 429, headers: { "Retry-After": "30" } }) : new Response("", { status: 404 })));
    fill();
    click("Enregistrer le mot de passe");
    expect(await screen.findByText("Trop de tentatives. Réessayez dans 0:30.")).toBeTruthy();
    fill();
    expect((screen.getByRole("button", { name: "Enregistrer le mot de passe" }) as HTMLButtonElement).disabled).toBe(true);
  });
});
