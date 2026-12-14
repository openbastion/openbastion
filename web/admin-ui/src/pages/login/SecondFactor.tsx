import type { ReactNode } from "react";
import { Api } from "../../shared/api";
import { Notice } from "../../shared/Notice";
import { useAppTranslation } from "../../shared/i18n";
import { CeremonyError, Challenge, Credentials, EnrollText, SecondFactor as SharedSecondFactor, SecondFactorText, WebAuthnError } from "@openbastion/auth-ui";

// The second step of a login whose password was right, when its roles require a second factor
// (ADR-0062, ADR-0065, ADR-0066): the shared ceremony of @openbastion/auth-ui (ADR-0165), with the
// Admin UI's words and its way of saying a refusal.

// The Admin UI's words for the shared second factor and its enrollment (ADR-0165).
export function useFactorText(): { secondFactor: SecondFactorText; enroll: EnrollText } {
  const { t } = useAppTranslation();
  const k = (key: string) => t(`secondFactor.${key}`);
  return {
    secondFactor: {
      aria: k("aria"),
      back: k("back"),
      title: k("title"),
      description: k("description"),
      keyOnly: k("keyOnly"),
      account: k("account"),
      tabsAria: k("tabsAria"),
      tabKey: k("tabKey"),
      tabCode: k("tabCode"),
      tabPush: k("tabPush"),
      keyHint: k("keyHint"),
      pushHint: k("pushHint"),
      pushStart: k("pushStart"),
      pushWaiting: k("pushWaiting"),
      pushExpired: k("pushExpired"),
      codeFormAria: k("codeFormAria"),
      codeLabel: k("codeLabel"),
      codeHint: k("codeHint"),
      validate: k("validate"),
      useKey: k("useKey"),
      addKey: k("addKey"),
      useRecovery: k("useRecovery"),
      recoveryFormAria: k("recoveryFormAria"),
      recoveryLabel: k("recoveryLabel"),
      recoveryHint: k("recoveryHint"),
      recoveryBack: k("recoveryBack"),
      trustDevice: (days) => t("secondFactor.trustDevice", { days }),
      trustedDeviceName: k("trustedDeviceName"),
      trustedDeviceNameDefault: k("trustedDeviceNameDefault"),
      trustedDeviceNameHint: k("trustedDeviceNameHint"),
      helpTitle: k("helpTitle"),
      helpBody: k("helpBody"),
    },
    enroll: {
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
      stepPrepare: k("stepPrepare"),
      stepRegister: k("stepRegister"),
      stepName: k("stepName"),
      stepConfirm: k("stepConfirm"),
      prepareHint: k("prepareHint"),
      browserUnsupported: k("browserUnsupported"),
      keyCreatedHint: k("keyCreatedHint"),
      registerHint: k("registerHint"),
      registerKey: k("registerKey"),
      retryRegistration: k("retryRegistration"),
      nameHint: k("nameHint"),
      confirmHint: k("confirmHint"),
      confirmEnrollment: k("confirmEnrollment"),
      restartEnrollment: k("restartEnrollment"),
      registeredTitle: k("registeredTitle"),
      registeredDescription: k("registeredDescription"),
      defaultKeyName: k("defaultKeyName"),
      backupKeyHint: k("backupKeyHint"),
      continueAfterEnrollment: k("continueAfterEnrollment"),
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
      keyName: k("keyName"),
      keyNameHint: k("keyNameHint"),
      kindLegend: k("kindLegend"),
      kindSecurityKey: k("kindSecurityKey"),
      kindSecurityKeyHint: k("kindSecurityKeyHint"),
      kindPasskey: k("kindPasskey"),
      kindPasskeyHint: k("kindPasskeyHint"),
      enrollKey: k("enrollKey"),
      signThenAdd: k("signThenAdd"),
      receiveSecret: k("receiveSecret"),
      secretHint: k("secretHint"),
      secret: k("secret"),
      uri: k("uri"),
    },
  };
}

// The package's own refusals have no words; the API's are said as the rest of the Admin UI says them.
export function useFactorError(): (error: unknown) => ReactNode {
  const { t } = useAppTranslation();
  const k = (key: string) => t(`secondFactor.${key}`);
  return (error) => {
    if (error instanceof WebAuthnError) return <Notice error={new Error(k(error.reason === "no-options" ? "keyNoOptions" : "keyNoAnswer"))} />;
    if (error instanceof CeremonyError) {
      const key = error.reason === "bad-code" ? "badCode" : error.reason === "bad-recovery-code" ? "badRecoveryCode" : error.reason === "no-enrollment-code" ? "noEnrollmentCode" : "factorNotOffered";
      return <Notice error={new Error(k(key))} />;
    }
    return <Notice error={error} />;
  };
}

// The second step alone, as the login page draws it inside AuthFlow (ADR-0062, ADR-0065,
// ADR-0066): kept for the tests of the ceremonies.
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
  const text = useFactorText();
  const renderError = useFactorError();
  return (
    <SharedSecondFactor
      post={(path, body) => api.request("POST", path, body)}
      challenge={challenge}
      identifier={identifier}
      credentials={credentials}
      onToken={onToken}
      onCancel={onCancel}
      renderError={renderError}
      text={text.secondFactor}
      enrollText={text.enroll}
    />
  );
}
