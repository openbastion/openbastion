import { FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, Form, Input, Label, mutedTextClass } from "@openbastion/ui";
import { WebAuthnError, type Credentials } from "@openbastion/auth-ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import type { RecoveryCodesState } from "./devices";
import { generateWithCode, generateWithKey, loadRecoveryCodes, startRecoveryCodes, type RecoveryProof } from "./recovery";

// The holder's recovery codes (ADR-0177): how many are left, and the generation of a new set,
// which asks for the factor the account holds. The ten codes are shown once, then forgotten: the
// page keeps them in its state only until the holder says they have them.

type View =
  | { phase: "loading" }
  | { phase: "ready"; state?: RecoveryCodesState }
  | { phase: "proving"; state?: RecoveryCodesState; proof: RecoveryProof }
  | { phase: "shown"; codes: string[] }
  | { phase: "off" }
  | { phase: "expired" }
  | { phase: "unavailable" };

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

export function MyRecoveryCodes({ api, onSignOut, credentials }: { api: Api; onSignOut: () => void; credentials?: Credentials }) {
  const [view, setView] = useState<View>({ phase: "loading" });
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string | null>(null);
  const inFlight = useRef<AbortController | null>(null);
  const t = text.profile.recovery;

  const load = useCallback(() => {
    inFlight.current?.abort();
    const ctl = new AbortController();
    inFlight.current = ctl;
    setView({ phase: "loading" });
    loadRecoveryCodes(api, ctl.signal)
      .then((state) => { if (!ctl.signal.aborted) setView(state === null ? { phase: "unavailable" } : { phase: "ready", state }); })
      .catch((err) => { if (!ctl.signal.aborted) setView(err instanceof ApiError && err.status === 401 ? { phase: "expired" } : { phase: "unavailable" }); });
  }, [api]);

  useEffect(() => {
    load();
    return () => inFlight.current?.abort();
  }, [load]);

  function refused(err: unknown, state?: RecoveryCodesState) {
    if (err instanceof ApiError && err.status === 401) return setView({ phase: "expired" });
    if (err instanceof ApiError && err.status === 404) return setView({ phase: "off" });
    if (err instanceof WebAuthnError) return setRefusal(t.keyNoAnswer);
    if (err instanceof ApiError && err.status === 403) {
      setView({ phase: "ready", state });
      return setRefusal(t.proofRefused);
    }
    if (err instanceof ApiError && err.status === 409) return setRefusal(t.notOffered);
    if (err instanceof ApiError && err.status === 429) return setRefusal(t.tooMany);
    setRefusal(t.failed);
  }

  async function act(work: () => Promise<void>, state?: RecoveryCodesState) {
    setBusy(true);
    setRefusal(null);
    try {
      await work();
    } catch (err) {
      refused(err, state);
    } finally {
      setBusy(false);
    }
  }

  const start = (state?: RecoveryCodesState) =>
    act(async () => {
      const proof = await startRecoveryCodes(api);
      if (!proof) return setRefusal(t.failed);
      setCode("");
      setView({ phase: "proving", state, proof });
    }, state);

  const shown = (codes: string[] | null) => (codes ? setView({ phase: "shown", codes }) : setRefusal(t.failed));

  function withCode(e: FormEvent, proof: RecoveryProof, state?: RecoveryCodesState) {
    e.preventDefault();
    const sent = code;
    setCode("");
    act(async () => shown(await generateWithCode(api, proof, sent)), state);
  }

  const withKey = (proof: RecoveryProof, state?: RecoveryCodesState) => act(async () => shown(await generateWithKey(api, proof, credentials)), state);

  const alert = refusal ? <Alert tone="danger">{refusal}</Alert> : null;
  let body = null;
  switch (view.phase) {
    case "loading":
      body = <p role="status">{t.loading}</p>;
      break;
    case "expired":
      body = <Alert tone="warning">{text.catalogue.expired}{" "}<Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert>;
      break;
    case "unavailable":
      body = <Alert tone="danger">{t.unavailable}</Alert>;
      break;
    case "off":
      body = <p className={mutedTextClass}>{t.off}</p>;
      break;
    case "ready": {
      const s = view.state;
      body = (
        <>
          {alert}
          {s ? (
            <p>
              {s.remaining === 0 ? <Badge tone="danger">{t.noneLeft}</Badge> : s.remaining <= 2 ? <Badge tone="warning">{t.left(s.remaining)}</Badge> : <Badge tone="success">{t.left(s.remaining)}</Badge>}{" "}
              {t.generatedOn} <time dateTime={s.createdAt}>{when().format(new Date(s.createdAt))}</time>
            </p>
          ) : (
            <p className={mutedTextClass}>{t.never}</p>
          )}
          <p className={mutedTextClass}>{s ? t.replaceHint : t.firstHint}</p>
          <Button type="button" variant="secondary" disabled={busy} onClick={() => start(s)}>{s ? t.regenerate : t.generate}</Button>
        </>
      );
      break;
    }
    case "proving": {
      const { proof, state } = view;
      body = (
        <>
          {alert}
          <p>{t.proveHint}</p>
          {proof.factors.includes("webauthn") ? (
            <Button type="button" variant="primary" disabled={busy} onClick={() => withKey(proof, state)}>{t.withKey}</Button>
          ) : null}
          {proof.factors.includes("totp") ? (
            <Form className="flex flex-wrap items-end gap-2" aria-label={t.codeFormAria} onSubmit={(e) => withCode(e, proof, state)}>
              <Label>
                {t.codeLabel}
                <Input name="code" inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6}" maxLength={6} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))} required />
              </Label>
              <Button type="submit" variant="primary" disabled={busy || code.length !== 6}>{t.withCode}</Button>
            </Form>
          ) : null}
          <Button type="button" variant="ghost" disabled={busy} onClick={() => { setRefusal(null); setView({ phase: "ready", state }); }}>{t.cancel}</Button>
        </>
      );
      break;
    }
    case "shown":
      body = (
        <>
          <Alert tone="warning">{t.onceOnly}</Alert>
          <ol className="my-4 grid list-decimal gap-x-8 gap-y-2 pl-6 font-mono sm:grid-cols-2" aria-label={t.codesAria}>
            {view.codes.map((c) => <li key={c}><code>{c}</code></li>)}
          </ol>
          <Button type="button" variant="primary" onClick={load}>{t.done}</Button>
        </>
      );
      break;
  }
  return (
    <section aria-labelledby="portal-recovery-title" aria-busy={busy || view.phase === "loading"}>
      <h3 id="portal-recovery-title">{t.title}</h3>
      {body}
    </section>
  );
}
