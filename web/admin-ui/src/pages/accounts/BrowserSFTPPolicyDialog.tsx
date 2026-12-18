import { FormEvent, useState } from "react";
import { Alert, Button, Checkbox, Label, formActionsClass, hintClass } from "@openbastion/ui";
import { Account, BrowserSFTPPolicy } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { accountDialogFormClass } from "./account-dialog-classes";
import { useAppTranslation } from "../../shared/i18n";

// Browser SFTP is disabled on every account until an administrator explicitly grants each
// direction. The Vault and SSH Proxy enforce these grants independently; this form is only UX.
export function BrowserSFTPPolicyDialog({
  account,
  error,
  onSave,
  onCancel,
}: {
  account: Account;
  error?: string;
  onSave: (policy: BrowserSFTPPolicy) => Promise<boolean>;
  onCancel: () => void;
}) {
  const { t } = useAppTranslation();
  const [policy, setPolicy] = useState<BrowserSFTPPolicy>(account.browserSftpPolicy ?? { uploadEnabled: false, downloadEnabled: false });
  const [working, setWorking] = useState(false);

  async function save(value: BrowserSFTPPolicy) {
    setWorking(true);
    try { if (await onSave(value)) onCancel(); }
    finally { setWorking(false); }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    void save(policy);
  }

  return (
    <Modal
      open
      onOpenChange={(open) => { if (!open && !working) onCancel(); }}
      title={t("accounts.browserSFTPPolicy.title", { id: account.id })}
      description={t("accounts.browserSFTPPolicy.description")}
    >
      <form className={accountDialogFormClass} onSubmit={submit} aria-label={t("accounts.browserSFTPPolicy.title", { id: account.id })}>
        <fieldset>
          <legend>{t("accounts.browserSFTPPolicy.directions")}</legend>
          <Label className="check">
            <Checkbox checked={policy.uploadEnabled} onChange={(event) => setPolicy({ ...policy, uploadEnabled: event.target.checked })} />
            {t("accounts.browserSFTPPolicy.upload")}
          </Label>
          <Label className="check">
            <Checkbox checked={policy.downloadEnabled} onChange={(event) => setPolicy({ ...policy, downloadEnabled: event.target.checked })} />
            {t("accounts.browserSFTPPolicy.download")}
          </Label>
        </fieldset>
        <p data-slot="hint" className={hintClass}>{t("accounts.browserSFTPPolicy.hint")}</p>
        {error ? <Alert tone="danger">{error}</Alert> : null}
        <div className={formActionsClass}>
          <Button type="button" disabled={working} onClick={onCancel}>{t("common.actions.cancel")}</Button>
          <Button type="submit" variant="primary" disabled={working}>
            {working ? t("common.actions.working") : t("accounts.browserSFTPPolicy.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
