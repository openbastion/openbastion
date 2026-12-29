import { FormEvent, useState } from "react";
import { Alert, AppConfirmDialog, Button, FormField, Input, Textarea, formActionsClass, hintClass } from "@openbastion/ui";
import type { Account, KubernetesTarget } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { useAppTranslation } from "../../shared/i18n";

export type KubernetesAuthority = Pick<KubernetesTarget, "certificateAuthority" | "serverName">;

// The cluster an account recognises (ADR-0238 §6): whoever changes it decides which server receives
// the token. The Vault checks the certificates; the terminals already open keep their connection.
export function KubernetesAuthorityDialog({ account, error, onSave, onCancel }: { account: Account; error?: string; onSave: (value: KubernetesAuthority) => Promise<boolean>; onCancel: () => void }) {
  const { t } = useAppTranslation();
  const [certificateAuthority, setAuthority] = useState(account.kubernetes?.certificateAuthority ?? "");
  const [serverName, setServerName] = useState(account.kubernetes?.serverName ?? "");
  const [working, setWorking] = useState(false);

  async function submit(event: FormEvent) {
    event.preventDefault();
    setWorking(true);
    try {
      if (await onSave({ certificateAuthority, serverName })) onCancel();
    } finally {
      setWorking(false);
    }
  }

  const title = t("accounts.kubernetes.authority.title", { id: account.id });
  return (
    <Modal open onOpenChange={(open) => { if (!open && !working) onCancel(); }} title={title} description={t("accounts.kubernetes.authority.description")}>
      <form className="grid gap-4" onSubmit={(event) => void submit(event)} aria-label={title}>
        <FormField id="kubernetes-server-name" label={t("accounts.onboard.serverName")} description={t("accounts.onboard.serverNameHint")} required>
          <Input value={serverName} onChange={(e) => setServerName(e.target.value)} maxLength={253} autoComplete="off" spellCheck={false} />
        </FormField>
        <FormField id="kubernetes-authority" label={t("accounts.onboard.certificateAuthority")} required>
          <Textarea value={certificateAuthority} onChange={(e) => setAuthority(e.target.value)} rows={8} spellCheck={false} />
        </FormField>
        <p data-slot="hint" className={hintClass}>{t("accounts.kubernetes.authority.hint")}</p>
        {error ? <Alert tone="danger">{error}</Alert> : null}
        <div className={formActionsClass}>
          <Button type="button" disabled={working} onClick={onCancel}>{t("common.actions.cancel")}</Button>
          <Button type="submit" variant="primary" disabled={working}>{working ? t("common.actions.working") : t("accounts.kubernetes.authority.save")}</Button>
        </div>
      </form>
    </Modal>
  );
}

// Whether the sessions of an account may enter a container that reaches its node (ADR-0238 §10):
// leaving such a container is taking the machine, so allowing it is confirmed in red.
export function KubernetesNodeAccessDialog({ account, error, onSave, onCancel }: { account: Account; error?: string; onSave: (allowed: boolean) => Promise<boolean>; onCancel: () => void }) {
  const { t } = useAppTranslation();
  const allow = !account.kubernetes?.nodeAccessAllowed;
  const next = allow ? "allow" : "refuse";
  return (
    <AppConfirmDialog
      title={t(`accounts.kubernetes.node.title.${next}`, { id: account.id })}
      description={t(`accounts.kubernetes.node.description.${next}`)}
      confirmLabel={t(`accounts.kubernetes.node.confirm.${next}`)}
      cancelLabel={t("common.actions.cancel")}
      workingLabel={t("common.actions.working")}
      danger={allow}
      error={error}
      onConfirm={() => onSave(allow)}
      onCancel={onCancel}
    />
  );
}
