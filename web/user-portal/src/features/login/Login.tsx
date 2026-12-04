import { FormEvent, useState } from "react";
import { Button, Form, FormField, Input } from "@openbastion/ui";
import { Api, ApiError } from "../../shared/api";
import { text } from "../../shared/text";

// Login to the portal (UP-01): a local account (POST /auth/login) and, when its roles require it, a
// one-time code (POST /auth/mfa/verify, ADR-0062). The other ways in — a directory, a federated
// provider, a security key, an enrollment — are not here yet: a challenge this page cannot answer
// is said, never guessed past. The password and the code leave the page with the login.

type Challenge = { challenge: string };

// totpChallenge: the challenge of a right password whose roles require a code this page can ask.
// null for any other refusal; "other" for a second factor the portal does not take yet.
function totpChallenge(err: unknown): Challenge | "other" | null {
  if (!(err instanceof ApiError) || err.status !== 401) return null;
  const b = err.body as { mfa?: unknown; challenge?: unknown; factors?: unknown } | undefined;
  if (b?.mfa !== "required" && b?.mfa !== "enrollment_required") return null;
  const factors = Array.isArray(b.factors) ? b.factors : ["totp"]; // before ADR-0065: TOTP only
  if (b.mfa !== "required" || typeof b.challenge !== "string" || !factors.includes("totp")) return "other";
  return { challenge: b.challenge };
}

function refusal(err: unknown, wrong: string): string {
  if (err instanceof ApiError) {
    if (err.status === 401 || err.status === 400 || err.status === 403) return wrong;
    if (err.status === 429) return text.login.tooMany;
  }
  return text.login.unavailable;
}

export function Login({ api, onToken }: { api: Api; onToken: (token: string) => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [challenge, setChallenge] = useState<Challenge | null>(null);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function signIn(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.request<{ accessToken: string }>("POST", "/auth/login", { username, password });
      setPassword("");
      onToken(r.accessToken);
    } catch (err) {
      const mfa = totpChallenge(err);
      setPassword("");
      if (mfa === "other") setError(text.login.otherFactor);
      else if (mfa) setChallenge(mfa);
      else setError(refusal(err, text.login.refused));
    } finally {
      setBusy(false);
    }
  }

  async function verify(e: FormEvent) {
    e.preventDefault();
    if (!challenge) return;
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.request<{ accessToken: string }>("POST", "/auth/mfa/verify", { challenge: challenge.challenge, code });
      setCode("");
      onToken(r.accessToken);
    } catch (err) {
      setCode("");
      setError(refusal(err, text.login.codeRefused));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="portal-login" id="main-content">
      <section className="ob-surface portal-login-card" aria-labelledby="portal-login-title">
        <h1 id="portal-login-title">{text.login.title}</h1>
        {error ? <div role="alert" className="ob-notice ob-notice--error"><p>{error}</p></div> : null}
        {challenge ? (
          <Form onSubmit={verify} aria-labelledby="portal-login-title">
            <FormField id="portal-login-code" label={text.login.code} description={text.login.codeHelp} required>
              <Input value={code} onChange={(e) => setCode(e.target.value)} inputMode="numeric" autoComplete="one-time-code" maxLength={8} />
            </FormField>
            <Button type="submit" variant="primary" disabled={busy || code.trim() === ""}>{busy ? text.login.working : text.login.verify}</Button>
          </Form>
        ) : (
          <Form onSubmit={signIn} aria-labelledby="portal-login-title">
            <FormField id="portal-login-username" label={text.login.username} required>
              <Input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" />
            </FormField>
            <FormField id="portal-login-password" label={text.login.password} required>
              <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" />
            </FormField>
            <Button type="submit" variant="primary" disabled={busy || username.trim() === "" || password === ""}>{busy ? text.login.working : text.login.submit}</Button>
          </Form>
        )}
      </section>
    </main>
  );
}
