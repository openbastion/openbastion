import { useState } from "react";
import { Alert, Button, FormField, Textarea, hintClass } from "@openbastion/ui";
import { Account } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";

// What an administrator installs on the target of an account that opens with a certificate
// (ADR-0226): one line, public, that accepts the certificates of this account and of no other. The
// Vault writes it; nothing is composed here.
export function AuthorityLine({ account, line }: { account: Account; line: string }) {
  const { t } = useAppTranslation();
  const [copied, setCopied] = useState<boolean>();

  async function copy() {
    try {
      await navigator.clipboard.writeText(line);
      setCopied(true);
    } catch {
      setCopied(false); // no clipboard here, or refused: the line can still be selected
    }
  }

  return (
    <>
      <FormField id="authority-line" label={t("accounts.authorityLine.line")}>
        <Textarea value={line} readOnly rows={7} spellCheck={false} onFocus={(e) => e.target.select()} />
      </FormField>
      <Button type="button" onClick={() => void copy()}>{t("accounts.authorityLine.copy")}</Button>
      {copied === true ? <Alert tone="success">{t("accounts.authorityLine.copied")}</Alert> : null}
      {copied === false ? <Alert tone="danger">{t("accounts.authorityLine.copyFailed")}</Alert> : null}
      <p data-slot="hint" className={hintClass}>{t("accounts.authorityLine.where", { user: account.username })}</p>
      <p data-slot="hint" className={hintClass}>{t("accounts.authorityLine.never")}</p>
    </>
  );
}
