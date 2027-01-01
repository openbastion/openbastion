import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Login } from "./Login";
import { FederatedCallback } from "./FederatedCallback";
import { fakeApi } from "../../test-helpers";

// ADR-0243 rule 6: where the tab keeps its secret, and what a start carries of it.
const tabKey = "openbastion.federated-login";
const challenge = expect.stringMatching(/^[A-Za-z0-9_-]{43}$/);

describe("Login", () => {
  it("is the shared sign-in page (ADR-0168): the reference composition, the Admin UI's accent, and only implemented guarantees", () => {
    const { api } = fakeApi({});
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    expect(screen.getByRole("complementary", { name: "Présentation d'OpenBastion" })).toBeTruthy();
    expect(screen.getByText("OpenBastion", { selector: "aside strong" })).toBeTruthy();
    // The accent is the attribute's, read by the tokens: no colour of the application's own.
    expect(screen.getByRole("main").dataset.portal).toBe("admin");
    expect(screen.getByText("Administration")).toBeTruthy();
    expect(screen.getByText(/© 2026 OpenBastion — GNU Affero General Public License v3.0 \(AGPL-3.0-only\)/)).toBeTruthy();
    const legalLinks = screen.getByRole("navigation", { name: "Licence et code source" });
    expect(within(legalLinks).getByRole("link", { name: /Code source/ })).toBeTruthy();
    expect(within(legalLinks).getByRole("link", { name: "Texte de la licence" })).toBeTruthy();
    expect(legalLinks.closest("main footer")).not.toBeNull();
    const brandHeading = screen.getByRole("heading", { name: "Vos accès privilégiés. La confiance en plus." });
    expect(brandHeading.querySelectorAll(":scope > span")).toHaveLength(2);
    expect(brandHeading.querySelector(":scope > span:first-child")?.textContent).toBe("Vos accès privilégiés.");
    expect(brandHeading.querySelector(":scope > span:last-child")?.textContent).toBe("La confiance en plus.");
    expect(screen.getByText("MFA appliquée selon la politique d'accès")).toBeTruthy();
    expect(screen.getByText("Sessions chiffrées et intégralement tracées")).toBeTruthy();
    expect(screen.getByText("Secrets conservés dans le coffre-fort")).toBeTruthy();
    expect(screen.getByText("OPENBASTION / ACCÈS PRIVILÉGIÉS")).toBeTruthy();
    expect(screen.getByText("Déploiement sur site ou dans le cloud")).toBeTruthy();
    const mark = document.querySelector("aside span[aria-hidden='true'] svg path");
    expect(mark?.getAttribute("d")).toContain("M13 0L0 5.5");
    expect(screen.getByRole("form", { name: "Connexion à OpenBastion" })).toBeTruthy();
  });

  it("offers the shared passkey action only when the Gateway confirms it", async () => {
    const { api, calls } = fakeApi({
      "GET /auth/passkey": { body: { enabled: true } },
      "POST /auth/passkey/start": { body: { challenge: "ch", expiresIn: 300, webauthn: { publicKey: { challenge: "AQID", rpId: "localhost", userVerification: "required" } } } },
      "POST /auth/passkey/verify": { body: { accessToken: "passkey-admin" } },
    });
    const get = vi.fn().mockResolvedValue({ id: "Cgs", rawId: new Uint8Array([10, 11]).buffer, type: "public-key", response: { clientDataJSON: new Uint8Array([1]).buffer, authenticatorData: new Uint8Array([2]).buffer, signature: new Uint8Array([3]).buffer, userHandle: new Uint8Array([4]).buffer }, getClientExtensionResults: () => ({}) });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} navigate={vi.fn()} credentials={{ get, create: vi.fn() }} />);
    fireEvent.click(await screen.findByRole("button", { name: "Se connecter avec une passkey" }));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("passkey-admin"));
    expect(calls.filter((c) => c.method === "POST").map((c) => c.path)).toEqual(["/auth/passkey/start", "/auth/passkey/verify"]);
    expect(calls.find((c) => c.path === "/auth/passkey/start")?.body).toEqual({});
  });

  it("remembers only the email address after an explicit opt-in and successful sign-in", async () => {
    const key = "openbastion.login.remembered-username";
    window.localStorage.removeItem(key);
    const { api } = fakeApi({ "POST /auth/login": { body: { accessToken: "remembered-token", expiresIn: 3600 } } });
    const onToken = vi.fn();
    const first = render(<Login api={api} onToken={onToken} navigate={vi.fn()} />);

    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "alice@example.test" } });

    fireEvent.click(screen.getByRole("checkbox", { name: "Se souvenir de mon adresse e-mail" }));
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "never-store-this" } });
    fireEvent.click(screen.getByText("Se connecter"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("remembered-token"));

    expect(window.localStorage.getItem(key)).toBe("alice@example.test");
    expect(window.localStorage.getItem(key)).not.toContain("never-store-this");
    first.unmount();

    const { api: nextApi } = fakeApi({});
    render(<Login api={nextApi} onToken={vi.fn()} navigate={vi.fn()} />);
    expect((screen.getByLabelText("Utilisateur") as HTMLInputElement).value).toBe("alice@example.test");
    const remember = screen.getByRole("checkbox", { name: "Se souvenir de mon adresse e-mail" });
    expect((remember as HTMLInputElement).checked).toBe(true);
    fireEvent.click(remember);
    expect(window.localStorage.getItem(key)).toBeNull();
  });

  it("places enterprise SSO before local credentials and toggles password visibility", () => {
    const { api } = fakeApi({});
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    const sso = screen.getByRole("button", { name: "Se connecter avec le fournisseur d'identité" });
    const form = screen.getByRole("form", { name: "Connexion à OpenBastion" });
    expect(Boolean(sso.compareDocumentPosition(form) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
    expect(screen.getByText("ou avec votre compte")).toBeTruthy();

    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "alice" } });
    fireEvent.click(screen.getByText("Continuer"));
    const password = screen.getByLabelText("Mot de passe");
    expect(password.getAttribute("type")).toBe("password");
    fireEvent.click(screen.getByRole("button", { name: "Afficher" }));
    expect(password.getAttribute("type")).toBe("text");
    fireEvent.click(screen.getByRole("button", { name: "Masquer" }));
    expect(password.getAttribute("type")).toBe("password");
  });

  it("logs in with a local account and hands the token on", async () => {
    const { api, calls } = fakeApi({ "POST /auth/login": { body: { accessToken: "tok", expiresIn: 3600 } } });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} navigate={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "alice" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw-123" } });
    fireEvent.click(screen.getByText("Se connecter"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("tok"));
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ username: "alice", password: "pw-123" });
  });

  it("offers the directory when the Gateway says it is on, and logs in through it by default", async () => {
    const { api, calls } = fakeApi({
      "GET /auth/ldap": { body: { enabled: true } },
      "POST /auth/ldap/login": { body: { accessToken: "dir-tok", expiresIn: 3600 } },
    });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} navigate={vi.fn()} />);
    const directory = await screen.findByLabelText("Annuaire de l'entreprise");
    await waitFor(() => expect((directory as HTMLInputElement).checked).toBe(true));
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "alice" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "dir-pw" } });
    fireEvent.click(screen.getByText("Se connecter"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("dir-tok"));
    const post = calls.filter((c) => c.method === "POST");
    expect(post).toHaveLength(1);
    expect(post[0].path).toBe("/auth/ldap/login");
    expect(post[0].body).toEqual({ username: "alice", password: "dir-pw" });
  });

  it("logs in locally when the local account is chosen, the directory on", async () => {
    const { api, calls } = fakeApi({
      "GET /auth/ldap": { body: { enabled: true } },
      "POST /auth/login": { body: { accessToken: "local-tok", expiresIn: 3600 } },
    });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} navigate={vi.fn()} />);
    fireEvent.click(await screen.findByLabelText("Compte local"));
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "admin" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
    fireEvent.click(screen.getByText("Se connecter"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("local-tok"));
    expect(calls.filter((c) => c.method === "POST").map((c) => c.path)).toEqual(["/auth/login"]);
  });

  it("asks for the code when the password was right and a second factor is required, then logs in", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/login": { status: 401, body: { mfa: "required", challenge: "ch-1", expiresIn: 300 } },
      "POST /auth/mfa/verify": { body: { accessToken: "mfa-tok", expiresIn: 3600 } },
    });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} navigate={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "root" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
    fireEvent.click(screen.getByText("Se connecter"));
    expect(await screen.findByRole("heading", { name: "Vérifiez votre identité" })).toBeTruthy();
    expect(screen.getByText("root", { selector: "strong" })).toBeTruthy();
    expect(screen.queryByDisplayValue("pw")).toBeNull(); // the password is cleared before entering MFA
    expect(screen.getByText("Le code se renouvelle toutes les 30 secondes.")).toBeTruthy();
    expect(document.querySelectorAll("[data-otp-cell]")).toHaveLength(6);
    expect(screen.getByText("Vous n'avez plus accès à votre application ?")).toBeTruthy();
    const input = await screen.findByLabelText("Code de vérification") as HTMLInputElement;
    expect(input.dataset.slot).toBe("input"); // InputOTP, on the shared Input
    expect(input.maxLength).toBe(6);
    expect(input.autocomplete).toBe("one-time-code");
    expect(input.inputMode).toBe("numeric");
    expect(screen.queryByRole("alert")).toBeNull(); // a step, not an error
    const verify = screen.getByRole("button", { name: "Vérifier et continuer" });
    expect((verify as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(input, { target: { value: "12 34-56" } });
    expect((input as HTMLInputElement).value).toBe("123456");
    expect((verify as HTMLButtonElement).disabled).toBe(false);
    fireEvent.click(verify);
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("mfa-tok"));
    expect(calls.find((c) => c.path === "/auth/mfa/verify")?.body).toEqual({ challenge: "ch-1", code: "123456" });
  });

  it("returns to sign-in from the MFA step without sending a verification request", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/login": { status: 401, body: { mfa: "required", challenge: "ch-back", factors: ["totp"] } },
    });
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "root" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
    fireEvent.click(screen.getByText("Se connecter"));
    await screen.findByRole("heading", { name: "Vérifiez votre identité" });
    fireEvent.click(screen.getByRole("button", { name: "Retour à la connexion" }));
    expect(screen.getByLabelText("Mot de passe")).toBeTruthy();
    expect(calls.map((call) => call.path)).toEqual(["/auth/ldap", "/auth/passkey", "/auth/oidc", "/auth/saml", "/auth/login"]);
  });

  it("enrolls with the administrator's code, shows the secret once, and confirms with a first code", async () => {
    const { api, calls } = fakeApi({
      "POST /auth/login": { status: 401, body: { mfa: "enrollment_required", challenge: "ch-2", expiresIn: 300 } },
      "POST /auth/mfa/enroll": { body: { secret: "JBSWY3DPEHPK3PXP", otpauthUri: "otpauth://totp/OpenBastion:root?secret=JBSWY3DPEHPK3PXP" } },
      "POST /auth/mfa/enroll/confirm": { body: { accessToken: "enrolled-tok", expiresIn: 3600 } },
    });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} navigate={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "root" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
    fireEvent.click(screen.getByText("Se connecter"));
    fireEvent.change(await screen.findByLabelText("Code d'enrôlement"), { target: { value: "abcd-efgh" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.click(screen.getByText("Recevoir le secret"));
    expect(await screen.findByText("JBSWY3DPEHPK3PXP")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Code de vérification"), { target: { value: "654321" } });
    fireEvent.click(screen.getByText("Vérifier et continuer"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("enrolled-tok"));
    expect(calls.find((c) => c.path === "/auth/mfa/enroll")?.body).toEqual({ challenge: "ch-2", enrollmentCode: "abcd-efgh", factor: "totp" });
    expect(calls.find((c) => c.path === "/auth/mfa/enroll/confirm")?.body).toEqual({ challenge: "ch-2", code: "654321" });
  });

  it("treats a plain refusal as an error, never as a second-factor step", async () => {
    const { api } = fakeApi({ "POST /auth/login": { status: 401, body: { mfa: "required" } } }); // no challenge: not a step
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "root" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
    fireEvent.click(screen.getByText("Se connecter"));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByLabelText("Code de vérification")).toBeNull();
  });

  it("shows no directory choice when the Gateway does not say it is on", async () => {
    const { api, calls } = fakeApi({ "GET /auth/ldap": { body: { enabled: false } } });
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    await waitFor(() => expect(calls.some((c) => c.path === "/auth/ldap")).toBe(true));
    expect(screen.queryByLabelText("Annuaire de l'entreprise")).toBeNull();
  });

  it("says why a login is refused", async () => {
    const { api } = fakeApi({ "POST /auth/login": { status: 401, body: "invalid credentials" } });
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "a" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "b" } });
    fireEvent.click(screen.getByText("Se connecter"));
    expect((await screen.findByRole("alert")).textContent).toContain("401 — invalid credentials");
  });

  it("lists each directory by its label, and sends the one chosen by its id — never picked for the user (ADR-0076)", async () => {
    const { api, calls } = fakeApi({
      "GET /auth/ldap": { body: { enabled: true, directories: [{ id: "corp-ad", label: "Active Directory" }, { id: "openldap", label: "OpenLDAP" }] } },
      "POST /auth/ldap/login": { body: { accessToken: "dir-tok", expiresIn: 3600 } },
    });
    const onToken = vi.fn();
    render(<Login api={api} onToken={onToken} navigate={vi.fn()} />);
    const ad = (await screen.findByLabelText("Active Directory")) as HTMLInputElement;
    await waitFor(() => expect(ad.checked).toBe(true)); // the first, shown checked: what a submit sends
    fireEvent.click(screen.getByLabelText("OpenLDAP"));
    expect(screen.getByLabelText("Compte local")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "alice" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
    fireEvent.click(screen.getByText("Se connecter"));
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("dir-tok"));
    expect(calls.filter((c) => c.method === "POST").map((c) => c.body)).toEqual([{ directory: "openldap", username: "alice", password: "pw" }]);
  });

  it("offers one button per provider, each starting at its own (ADR-0076)", async () => {
    const { api, calls } = fakeApi({
      "GET /auth/oidc": { body: { enabled: true, providers: [{ id: "dex-a", label: "Dex A" }, { id: "partner", label: "Partenaire" }] } },
      "POST /auth/oidc/start": { body: { authorizationUrl: "https://idp.partner.example/authorize?state=s" } },
    });
    const navigate = vi.fn();
    render(<Login api={api} onToken={vi.fn()} navigate={navigate} />);
    fireEvent.click(await screen.findByText("Se connecter avec Partenaire"));
    await waitFor(() => expect(navigate).toHaveBeenCalledWith("https://idp.partner.example/authorize?state=s"));
    expect(screen.getByText("Se connecter avec Dex A")).toBeTruthy();
    expect(calls.find((c) => c.path === "/auth/oidc/start")?.body).toEqual({ provider: "partner", browserChallenge: challenge });
  });

  it("shows no provider button when the Gateway says federation is off", async () => {
    const { api, calls } = fakeApi({ "GET /auth/oidc": { body: { enabled: false, providers: [] } } });
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    await waitFor(() => expect(calls.some((c) => c.path === "/auth/oidc")).toBe(true));
    await waitFor(() => expect(screen.queryByText("Se connecter avec le fournisseur d'identité")).toBeNull());
  });

  it("keeps a secret in the tab and sends its SHA-256 alone (ADR-0243)", async () => {
    const { api, calls } = fakeApi({ "POST /auth/oidc/start": { body: { authorizationUrl: "https://idp.example/authorize?state=s" } } });
    const navigate = vi.fn();
    render(<Login api={api} onToken={vi.fn()} navigate={navigate} />);
    fireEvent.click(screen.getByText("Se connecter avec le fournisseur d'identité"));
    await waitFor(() => expect(navigate).toHaveBeenCalled());
    const secret = sessionStorage.getItem(tabKey) ?? "";
    expect(secret).toMatch(/^[A-Za-z0-9_-]{43}$/);
    const sum = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(secret)));
    const digest = btoa(String.fromCharCode(...sum)).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
    expect(calls.find((c) => c.path === "/auth/oidc/start")?.body).toEqual({ browserChallenge: digest });
    expect(JSON.stringify(calls)).not.toContain(secret);
    sessionStorage.clear();
  });

  it("starts a federated login by going to the provider's URL", async () => {
    const { api } = fakeApi({ "POST /auth/oidc/start": { body: { authorizationUrl: "https://idp.example/authorize?state=s" } } });
    const navigate = vi.fn();
    render(<Login api={api} onToken={vi.fn()} navigate={navigate} />);
    fireEvent.click(screen.getByText("Se connecter avec le fournisseur d'identité"));
    await waitFor(() => expect(navigate).toHaveBeenCalledWith("https://idp.example/authorize?state=s"));
  });
});

describe("Login, detection by domain (ADR-0180)", () => {
  const providers = { "GET /auth/oidc": { body: { enabled: true, providers: [{ id: "corp", label: "Corp" }] } } };
  const typeIdentifier = async (value: string) => {
    await screen.findByText("Se connecter avec Corp");
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value } });
    fireEvent.click(screen.getByText("Continuer"));
  };

  it("starts the provider of the identifier's domain, with the identifier as its login hint", async () => {
    const { api, calls } = fakeApi({
      ...providers,
      "POST /auth/discover": { body: { method: "oidc", provider: "corp" } },
      "POST /auth/oidc/start": { body: { authorizationUrl: "https://idp.example/authorize?state=s" } },
    });
    const navigate = vi.fn();
    render(<Login api={api} onToken={vi.fn()} navigate={navigate} />);
    await typeIdentifier(" alice@example.com ");
    await waitFor(() => expect(navigate).toHaveBeenCalledWith("https://idp.example/authorize?state=s"));
    expect(calls.filter((c) => c.method === "POST").map((c) => [c.path, c.body])).toEqual([
      ["/auth/discover", { identifier: "alice@example.com" }],
      ["/auth/oidc/start", { provider: "corp", loginHint: "alice@example.com", browserChallenge: challenge }],
    ]);
    expect(screen.queryByLabelText("Mot de passe")).toBeNull();
  });

  it("asks for the password when the domain is no provider's, or the discovery fails — nothing is imposed", async () => {
    for (const answer of [{ body: { method: "password" } }, { status: 503 }, { body: { method: "oidc" } }]) {
      const { api, calls } = fakeApi({ ...providers, "POST /auth/discover": answer });
      const navigate = vi.fn();
      const { unmount } = render(<Login api={api} onToken={vi.fn()} navigate={navigate} />);
      await typeIdentifier("alice@example.com");
      expect(await screen.findByLabelText("Mot de passe")).toBeTruthy();
      expect(calls.some((c) => c.path === "/auth/oidc/start")).toBe(false);
      expect(navigate).not.toHaveBeenCalled();
      unmount();
    }
  });

  it("asks nothing when no provider is configured", async () => {
    const { api, calls } = fakeApi({ "GET /auth/oidc": { body: { enabled: false, providers: [] } } });
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    await waitFor(() => expect(calls.some((c) => c.path === "/auth/oidc")).toBe(true));
    fireEvent.change(screen.getByLabelText("Utilisateur"), { target: { value: "alice@example.com" } });
    fireEvent.click(screen.getByText("Continuer"));
    expect(await screen.findByLabelText("Mot de passe")).toBeTruthy();
    expect(calls.some((c) => c.path === "/auth/discover")).toBe(false);
  });
});

describe("FederatedCallback", () => {
  beforeEach(() => sessionStorage.setItem(tabKey, "s".repeat(43)));
  afterEach(() => sessionStorage.clear());

  const at = (search: string) => ({ pathname: "/ui/oidc/callback", search }) as Location;

  it("wipes code and state from the address bar before sending them, once", async () => {
    const order: string[] = [];
    const replace = vi.spyOn(window.history, "replaceState").mockImplementation(() => order.push("replaceState"));
    const { api, calls } = fakeApi({ "POST /auth/oidc/callback": { body: { accessToken: "tok", expiresIn: 3600 } } });
    const request = api.request.bind(api);
    api.request = ((...a: Parameters<typeof request>) => (order.push("request"), request(...a))) as typeof api.request;
    const onToken = vi.fn();
    render(<FederatedCallback api={api} onToken={onToken} location={at("?code=c-1&state=s-1")} />);
    expect(screen.getByRole("main").dataset.portal).toBe("admin"); // the sign-in page's shell (ADR-0168)
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("tok"));
    expect(order).toEqual(["replaceState", "request"]);
    expect(replace).toHaveBeenCalledWith(null, "", "/ui/");
    expect(calls).toHaveLength(1);
    expect(calls[0].body).toEqual({ code: "c-1", state: "s-1", browserSecret: "s".repeat(43) });
    replace.mockRestore();
  });

  it("sends nothing for a login another tab, or another person, began (ADR-0243)", async () => {
    vi.spyOn(window.history, "replaceState").mockImplementation(() => {});
    sessionStorage.clear();
    const { api, calls } = fakeApi({ "POST /auth/oidc/callback": { body: { accessToken: "attacker" } } });
    const onToken = vi.fn();
    render(<FederatedCallback api={api} onToken={onToken} location={at("?code=c-1&state=s-1")} />);
    expect((await screen.findByRole("alert")).textContent).toContain("pas été commencée dans cet onglet");
    expect(calls).toHaveLength(0);
    expect(onToken).not.toHaveBeenCalled();
  });

  it("uses the tab's secret once", async () => {
    vi.spyOn(window.history, "replaceState").mockImplementation(() => {});
    const { api } = fakeApi({ "POST /auth/oidc/callback": { body: { accessToken: "tok" } } });
    const onToken = vi.fn();
    render(<FederatedCallback api={api} onToken={onToken} location={at("?code=c-1&state=s-1")} />);
    await waitFor(() => expect(onToken).toHaveBeenCalled());
    expect(sessionStorage.length).toBe(0);
  });

  it("sends nothing when the provider refused, or the return is incomplete", async () => {
    vi.spyOn(window.history, "replaceState").mockImplementation(() => {});
    for (const search of ["?error=access_denied&state=s", "?code=c", "?state=s"]) {
      const { api, calls } = fakeApi({});
      const { unmount } = render(<FederatedCallback api={api} onToken={vi.fn()} location={at(search)} />);
      expect(await screen.findByRole("alert")).toBeTruthy();
      expect(calls).toHaveLength(0);
      unmount();
    }
  });
});

describe("a login with a SAML provider (ADR-0243)", () => {
  beforeEach(() => sessionStorage.setItem(tabKey, "s".repeat(43)));
  afterEach(() => sessionStorage.clear());
  const at = (search: string) => ({ pathname: "/ui/saml/callback", search }) as Location;

  it("has its button beside the OIDC ones, and starts bound to the tab", async () => {
    const navigate = vi.fn();
    const { api, calls } = fakeApi({
      "GET /auth/oidc": { body: { enabled: true, providers: [{ id: "dex", label: "Dex" }] } },
      "GET /auth/saml": { body: { enabled: true, providers: [{ id: "corp", label: "Corp" }] } },
      "POST /auth/saml/start": { body: { authorizationUrl: "https://idp.example/sso?SAMLRequest=x" } },
    });
    render(<Login api={api} onToken={vi.fn()} navigate={navigate} />);
    fireEvent.click(await screen.findByRole("button", { name: /Corp/ }));
    await waitFor(() => expect(navigate).toHaveBeenCalledWith("https://idp.example/sso?SAMLRequest=x"));
    expect(screen.getByRole("button", { name: /Dex/ })).toBeTruthy();
    expect(calls.filter((c) => c.path.endsWith("/start"))).toEqual([expect.objectContaining({ path: "/auth/saml/start", body: { provider: "corp", browserChallenge: challenge } })]);
  });

  it("shows a SAML provider alone, without a nameless OIDC button", async () => {
    const { api } = fakeApi({ "GET /auth/oidc": { body: { enabled: false, providers: [] } }, "GET /auth/saml": { body: { enabled: true, providers: [{ id: "corp", label: "Corp" }] } } });
    render(<Login api={api} onToken={vi.fn()} navigate={vi.fn()} />);
    expect(await screen.findByRole("button", { name: /Corp/ })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("button", { name: /fournisseur d.identité/i })).toBeNull());
  });

  it("wipes the code from the address bar, then exchanges it once with the tab's secret", async () => {
    const replace = vi.spyOn(window.history, "replaceState").mockImplementation(() => {});
    const { api, calls } = fakeApi({ "POST /auth/saml/finish": { body: { accessToken: "tok" } } });
    const onToken = vi.fn();
    render(<FederatedCallback api={api} onToken={onToken} location={at("?code=c-1")} protocol="saml" />);
    await waitFor(() => expect(onToken).toHaveBeenCalledWith("tok"));
    expect(replace).toHaveBeenCalledWith(null, "", "/ui/");
    expect(calls.map((c) => [c.path, c.body])).toEqual([["/auth/saml/finish", { code: "c-1", browserSecret: "s".repeat(43) }]]);
    expect(sessionStorage.length).toBe(0);
  });

  it.each([
    ["?error=no_role", "aucun de vos groupes"],
    ["?error=refused&code=c&state=s", "le fournisseur a refusé la connexion"],
    ["?error=refused", "le fournisseur a refusé la connexion"],
    ["?error=unavailable", "réessayez plus tard"],
    ["?error=%3Cb%3Ex", "le fournisseur a refusé la connexion"],
    ["", "incomplet"],
  ])("says why at %s, and sends nothing", async (search, says) => {
    vi.spyOn(window.history, "replaceState").mockImplementation(() => {});
    const { api, calls } = fakeApi({});
    render(<FederatedCallback api={api} onToken={vi.fn()} location={at(search)} protocol="saml" />);
    expect((await screen.findByRole("alert")).textContent).toContain(says);
    expect(calls).toHaveLength(0);
  });

  it("sends nothing for a login another tab began", async () => {
    vi.spyOn(window.history, "replaceState").mockImplementation(() => {});
    sessionStorage.clear();
    const { api, calls } = fakeApi({ "POST /auth/saml/finish": { body: { accessToken: "attacker" } } });
    render(<FederatedCallback api={api} onToken={vi.fn()} location={at("?code=c-1")} protocol="saml" />);
    expect((await screen.findByRole("alert")).textContent).toContain("pas été commencée dans cet onglet");
    expect(calls).toHaveLength(0);
  });
});
