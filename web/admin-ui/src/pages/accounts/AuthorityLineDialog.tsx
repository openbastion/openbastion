import { useState } from "react";
import { Alert, Button, FormField, Textarea, formActionsClass, hintClass } from "@openbastion/ui";
import { Account } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { useAppTranslation } from "../../shared/i18n";
import { accountDialogFormClass } from "./account-dialog-classes";

// What an administrator installs on the target of an account that opens with a certificate
// (ADR-0226): one line, public, that accepts the certificates of this account and of no other. The
// Vault writes it; nothing is composed here.
export function AuthorityLineDialog({ account, onClose }: { account: Account; onClose: () => void }) {
  const { t } = useAppTranslation();
  const [copied, setCopied] = useState<boolean>();
  const line = account.sshAuthorityLine;

  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
    } catch {
      setCopied(false); // no clipboard here, or refused: the line can still be selected
    }
  }

  return (
    <Modal open onOpenChange={(open) => { if (!open) onClose(); }} title={t("accounts.authorityLine.title", { id: account.id })} description={t("accounts.authorityLine.description")}>
      <div className={accountDialogFormClass}>
        {line ? (
          <>
            <FormField id="authority-line" label={t("accounts.authorityLine.line")}>
              <Textarea value={line} readOnly rows={7} spellCheck={false} onFocus={(e) => e.target.select()} />
            </FormField>
            <p data-slot="hint" className={hintClass}>{t("accounts.authorityLine.where", { user: account.username })}</p>
            <p data-slot="hint" className={hintClass}>{t("accounts.authorityLine.never")}</p>
          </>
        ) : (
          <Alert tone="warning">{t("accounts.authorityLine.missing")}</Alert>
        )}
        {copied === true ? <Alert tone="success">{t("accounts.authorityLine.copied")}</Alert> : null}
        {copied === false ? <Alert tone="danger">{t("accounts.authorityLine.copyFailed")}</Alert> : null}
        <div className={formActionsClass}>
          <Button type="button" onClick={onClose}>{t("accounts.authorityLine.close")}</Button>
          {line ? <Button type="button" variant="primary" onClick={() => void copy(line)}>{t("accounts.authorityLine.copy")}</Button> : null}
        </div>
      </div>
    </Modal>
  );
}
