import { AppConfirmDialog } from "@openbastion/ui";
import type { Account } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";

// What the sessions of a database account may do (ADR-0237 §13). The Vault audits the change before
// it takes effect; the sessions already connected keep their mode.
export function DatabaseModeDialog({ account, error, onSave, onCancel }: { account: Account; error?: string; onSave: (mode: "read_only" | "read_write") => Promise<boolean>; onCancel: () => void }) {
  const { t } = useAppTranslation();
  const next = account.databaseMode === "read_write" ? "read_only" : "read_write";
  return (
    <AppConfirmDialog
      title={t(`accounts.databaseMode.title.${next}`, { id: account.id })}
      description={t(`accounts.databaseMode.description.${next}`)}
      confirmLabel={t(`accounts.databaseMode.confirm.${next}`)}
      cancelLabel={t("common.actions.cancel")}
      workingLabel={t("common.actions.working")}
      danger={next === "read_write"}
      error={error}
      onConfirm={() => onSave(next)}
      onCancel={onCancel}
    />
  );
}
