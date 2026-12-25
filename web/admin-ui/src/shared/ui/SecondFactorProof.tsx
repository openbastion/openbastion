import { RefObject, useState } from "react";
import { Button, Form, FormField, Input, formActionsClass } from "@openbastion/ui";
import { sign, WebAuthnError, type Credentials } from "@openbastion/auth-ui";
import { useAppTranslation } from "../i18n";
import type { ProofChallenge } from "../proofChallenge";

// The answer to a second-factor challenge: a code, or the security key. `why` says what it confirms.
export function SecondFactorProof({ why, formRef, challenge, credentials, working, onProof, onError, onCancel }: {
  why: string;
  formRef?: RefObject<HTMLFormElement | null>;
  challenge: ProofChallenge;
  credentials?: Credentials;
  working: boolean;
  onProof: (proof: { factor: "totp"; code: string } | { factor: "webauthn"; webauthn: unknown }) => void;
  onError: (message?: string) => void;
  onCancel: () => void;
}) {
  const { t } = useAppTranslation();
  const [code, setCode] = useState("");
  const [signing, setSigning] = useState(false);
  const busy = working || signing;
  const totp = challenge.factors.includes("totp");

  async function useKey() {
    setSigning(true);
    onError(undefined);
    try {
      onProof({ factor: "webauthn", webauthn: await sign(challenge.webauthn, credentials) });
    } catch (err) {
      onError(t(err instanceof WebAuthnError && err.reason === "no-options" ? "secondFactor.keyNoOptions" : "secondFactor.keyNoAnswer"));
    } finally {
      setSigning(false);
    }
  }

  return (
    <Form ref={formRef} aria-label={t("secondFactor.proof.title")} onSubmit={(event) => {
      event.preventDefault();
      const sent = code;
      setCode("");
      if (totp && /^\d{6}$/.test(sent)) onProof({ factor: "totp", code: sent });
    }}>
      <p className="m-0">{why}</p>
      {totp ? (
        <FormField id="second-factor-proof-code" label={t("secondFactor.codeLabel")} required>
          <Input inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy} value={code} onChange={(event) => setCode(event.target.value.replace(/\D/g, "").slice(0, 6))} />
        </FormField>
      ) : null}
      <div className={formActionsClass}>
        <Button disabled={busy} onClick={onCancel}>{t("common.actions.cancel")}</Button>
        {challenge.factors.includes("webauthn") ? <Button variant={totp ? "secondary" : "primary"} disabled={busy} onClick={() => void useKey()}>{t("secondFactor.useKey")}</Button> : null}
        {totp ? <Button type="submit" variant="primary" disabled={busy || code.length !== 6}>{busy ? t("common.actions.working") : t("secondFactor.validate")}</Button> : null}
      </div>
    </Form>
  );
}
