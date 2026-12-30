// A federated login ends in the tab that began it (ADR-0243 rule 6). The tab keeps a random secret
// and the start carries its SHA-256 alone. A return link opened anywhere else finds no secret, and
// the page sends nothing: otherwise a link could sign someone in to its sender's account.
//
// sessionStorage, not memory: the page is left for the provider's and loaded again. It is the
// tab's alone, and what it holds opens nothing by itself.
const key = "openbastion.federated-login";

const base64url = (bytes: Uint8Array) =>
  btoa(String.fromCharCode(...bytes))
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replaceAll("=", "");

/** Keeps a new secret for this tab, in place of any other, and returns what the start sends. */
export async function bindFederatedLogin(): Promise<{ browserChallenge: string }> {
  const secret = base64url(crypto.getRandomValues(new Uint8Array(32)));
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(secret));
  sessionStorage.setItem(key, secret);
  return { browserChallenge: base64url(new Uint8Array(digest)) };
}

/** The secret of the login this tab began, once; null if it began none. */
export function takeFederatedLogin(): string | null {
  try {
    const secret = sessionStorage.getItem(key);
    sessionStorage.removeItem(key);
    return secret;
  } catch {
    return null; // storage refused by the browser: no login began here
  }
}
