import { FormEvent, useState } from "react";
import { Alert, Button, Checkbox, Label, formActionsClass } from "@openbastion/ui";
import { Account } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { useAppTranslation } from "../../shared/i18n";
import { AuthorityLine } from "./AuthorityLine";
import { accountDialogFormClass } from "./account-dialog-classes";

// Converts an account with a stored password to a certificate per session (ADR-0226). The Vault
// erases the password for good: the line comes first, because the target must hold it before, and
// the button waits for the administrator's word on both.
export function ConvertToCertificateDialog({ account, line, error, onConvert, onCancel }: {
  account: Account;
  line: string;
  error?: string;
  onConvert: () => Promise<boolean>;
  onCancel: () => void;
}) {
  const { t } = useAppTranslation();
  const [installed, setInstalled] = useState(false);
  const [erase, setErase] = useState(false);
  const [working, setWorking] = useState(false);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!installed || !erase || working) return;
    setWorking(true);
    try { if (await onConvert()) onCancel(); }
    finally { setWorking(false); }
  }

  const title = t("accounts.convert.title", { id: account.id });
  return (
    <Modal open onOpenChange={(open) => { if (!open && !working) onCancel(); }} title={title} description={t("accounts.convert.description")}>
      <form className={accountDialogFormClass} onSubmit={(event) => void submit(event)} aria-label={title}>
        <AuthorityLine account={account} line={line} />
        <Label className="check">
          <Checkbox checked={installed} onChange={(event) => setInstalled(event.target.checked)} />
          {t("accounts.convert.installed")}
        </Label>
        <Label className="check">
          <Checkbox checked={erase} onChange={(event) => setErase(event.target.checked)} />
          {t("accounts.convert.erase")}
        </Label>
        <Alert tone="warning">{t("accounts.convert.stillValid", { user: account.username })}</Alert>
        {error ? <Alert tone="danger">{error}</Alert> : null}
        <div className={formActionsClass}>
          <Button type="button" disabled={working} onClick={onCancel}>{t("common.actions.cancel")}</Button>
          <Button type="submit" variant="danger" disabled={working || !installed || !erase}>
            {working ? t("common.actions.working") : t("accounts.convert.confirm")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
