import { Alert, Button, formActionsClass } from "@openbastion/ui";
import { Account } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { useAppTranslation } from "../../shared/i18n";
import { AuthorityLine } from "./AuthorityLine";
import { accountDialogFormClass } from "./account-dialog-classes";

// The line of an account that opens with a certificate already (ADR-0226).
export function AuthorityLineDialog({ account, onClose }: { account: Account; onClose: () => void }) {
  const { t } = useAppTranslation();
  const line = account.sshAuthorityLine;
  return (
    <Modal open onOpenChange={(open) => { if (!open) onClose(); }} title={t("accounts.authorityLine.title", { id: account.id })} description={t("accounts.authorityLine.description")}>
      <div className={accountDialogFormClass}>
        {line ? <AuthorityLine account={account} line={line} /> : <Alert tone="warning">{t("accounts.authorityLine.missing")}</Alert>}
        <div className={formActionsClass}>
          <Button type="button" onClick={onClose}>{t("accounts.authorityLine.close")}</Button>
        </div>
      </div>
    </Modal>
  );
}
