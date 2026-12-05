import { Api } from "../../shared/api";
import { Notice } from "../../shared/Notice";
import { useAppTranslation } from "../../shared/i18n";
import { CeremonyError, Challenge, Credentials, SecondFactor as SharedSecondFactor, WebAuthnError } from "@openbastion/auth-ui";

// The second step of a login whose password was right, when its roles require a second factor
// (ADR-0062, ADR-0065, ADR-0066): the shared ceremony of @openbastion/auth-ui (ADR-0165), with the
// Admin UI's words and its way of saying a refusal.
export function SecondFactor({
  api,
  challenge,
  onToken,
  onCancel,
  credentials,
  identifier,
}: {
  api: Api;
  challenge: Challenge;
  onToken: (t: string) => void;
  onCancel: () => void;
  credentials?: Credentials;
  identifier?: string;
}) {
  const { t } = useAppTranslation();
  const k = (key: string) => t(`secondFactor.${key}`);

  // The package's own refusals have no words; the API's are said as the rest of the Admin UI says them.
  function renderError(error: unknown) {
    if (error instanceof WebAuthnError) return <Notice error={new Error(k(error.reason === "no-options" ? "keyNoOptions" : "keyNoAnswer"))} />;
    if (error instanceof CeremonyError) {
      const key = error.reason === "bad-code" ? "badCode" : error.reason === "no-enrollment-code" ? "noEnrollmentCode" : "factorNotOffered";
      return <Notice error={new Error(k(key))} />;
    }
    return <Notice error={error} />;
  }

  return (
    <SharedSecondFactor
      className="second-factor"
      post={(path, body) => api.request("POST", path, body)}
      challenge={challenge}
      identifier={identifier}
      credentials={credentials}
      onToken={onToken}
      onCancel={onCancel}
      renderError={renderError}
      text={{
        aria: k("aria"),
        back: k("back"),
        title: k("title"),
        description: k("description"),
        keyOnly: k("keyOnly"),
        account: k("account"),
        tabsAria: k("tabsAria"),
        tabKey: k("tabKey"),
        tabCode: k("tabCode"),
        keyHint: k("keyHint"),
        codeFormAria: k("codeFormAria"),
        codeLabel: k("codeLabel"),
        codeHint: k("codeHint"),
        validate: k("validate"),
        useKey: k("useKey"),
        addKey: k("addKey"),
        helpTitle: k("helpTitle"),
        helpBody: k("helpBody"),
      }}
      enrollText={{
        enrollTitle: k("enrollTitle"),
        enrollFactor: k("enrollFactor"),
        enrollKeyOnly: k("enrollKeyOnly"),
        enrollAria: k("enrollAria"),
        addKeyTitle: k("addKeyTitle"),
        addKeyAria: k("addKeyAria"),
        addKeyHint: k("addKeyHint"),
        progress: (step, total) => t("secondFactor.progress", { step, total }),
        stepCode: k("stepCode"),
        stepFactor: k("stepFactor"),
        enrollmentCode: k("enrollmentCode"),
        enrollmentCodeHint: k("enrollmentCodeHint"),
        factorLegend: k("factorLegend"),
        factorKey: k("factorKey"),
        factorKeyHint: k("factorKeyHint"),
        factorApp: k("factorApp"),
        factorAppHint: k("factorAppHint"),
        next: k("next"),
        previous: k("previous"),
        keyCeremonyHint: k("keyCeremonyHint"),
        enrollKey: k("enrollKey"),
        signThenAdd: k("signThenAdd"),
        receiveSecret: k("receiveSecret"),
        secretHint: k("secretHint"),
        secret: k("secret"),
        uri: k("uri"),
      }}
    />
  );
}
