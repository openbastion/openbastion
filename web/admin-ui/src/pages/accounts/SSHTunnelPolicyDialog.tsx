import { FormEvent, useState } from "react";
import { Alert, Button, Input, Label, formActionsClass, hintClass } from "@openbastion/ui";
import { Account, SSHTunnelPolicy } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { accountDialogFormClass } from "./account-dialog-classes";
import { useAppTranslation } from "../../shared/i18n";

// The account's exact local-forwarding allowlist (ADR-0204). Empty means deny all; the proxy
// validates DNS/IP results and the session-scoped Authorization capability again at channel open.
export function SSHTunnelPolicyDialog({
  account,
  error,
  onSave,
  onCancel,
}: {
  account: Account;
  error?: string;
  onSave: (policy: SSHTunnelPolicy) => Promise<boolean>;
  onCancel: () => void;
}) {
  const { t } = useAppTranslation();
  const [policy, setPolicy] = useState<SSHTunnelPolicy>({ destinations: account.sshTunnelPolicy?.destinations ?? [] });
  const [working, setWorking] = useState(false);
  const [validationError, setValidationError] = useState<string>();

  function update(index: number, patch: Partial<SSHTunnelPolicy["destinations"][number]>) {
    setPolicy((current) => ({
      destinations: current.destinations.map((destination, i) => i === index ? { ...destination, ...patch } : destination),
    }));
    setValidationError(undefined);
  }

  function validate(value: SSHTunnelPolicy): boolean {
    if (value.destinations.length > 32) { setValidationError(t("accounts.sshTunnelPolicy.problems.tooMany")); return false; }
    const seen = new Set<string>();
    for (const destination of value.destinations) {
      const host = destination.host.trim().toLowerCase().replace(/\.$/, "");
      if (!host || !Number.isInteger(destination.port) || destination.port < 1 || destination.port > 65535) {
        setValidationError(t("accounts.sshTunnelPolicy.problems.invalidDestination"));
        return false;
      }
      const key = `${host}:${destination.port}`;
      if (seen.has(key)) { setValidationError(t("accounts.sshTunnelPolicy.problems.duplicate")); return false; }
      seen.add(key);
    }
    return true;
  }

  async function save(value: SSHTunnelPolicy) {
    if (!validate(value)) return;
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
      title={t("accounts.sshTunnelPolicy.title", { id: account.id })}
      description={t("accounts.sshTunnelPolicy.description")}
    >
      <form className={accountDialogFormClass} onSubmit={submit} aria-label={t("accounts.sshTunnelPolicy.title", { id: account.id })}>
        <fieldset>
          <legend>{t("accounts.sshTunnelPolicy.destinations")}</legend>
          {policy.destinations.length === 0 ? <p>{t("accounts.sshTunnelPolicy.empty")}</p> : null}
          {policy.destinations.map((destination, index) => (
            <div className="ssh-tunnel-destination" key={`${index}-${destination.host}`}>
              <Label>
                {t("accounts.sshTunnelPolicy.host")}
                <Input
                  value={destination.host}
                  autoComplete="off"
                  spellCheck={false}
                  required
                  maxLength={253}
                  onChange={(event) => update(index, { host: event.target.value })}
                  aria-label={t("accounts.sshTunnelPolicy.host")}
                />
              </Label>
              <Label>
                {t("accounts.sshTunnelPolicy.port")}
                <Input
                  type="number"
                  min={1}
                  max={65535}
                  step={1}
                  required
                  value={String(destination.port)}
                  onChange={(event) => update(index, { port: Number(event.target.value) })}
                  aria-label={t("accounts.sshTunnelPolicy.port")}
                />
              </Label>
              <Button type="button" variant="secondary" disabled={working} onClick={() => setPolicy((current) => ({ destinations: current.destinations.filter((_, i) => i !== index) }))}>
                {t("accounts.sshTunnelPolicy.remove")}
              </Button>
            </div>
          ))}
          <Button
            type="button"
            variant="secondary"
            disabled={working || policy.destinations.length >= 32}
            onClick={() => { setPolicy((current) => ({ destinations: [...current.destinations, { host: "", port: 22 }] })); setValidationError(undefined); }}
          >
            {t("accounts.sshTunnelPolicy.add")}
          </Button>
        </fieldset>
        <p data-slot="hint" className={hintClass}>{t("accounts.sshTunnelPolicy.hint")}</p>
        {validationError ? <Alert tone="danger">{validationError}</Alert> : null}
        {error ? <Alert tone="danger">{error}</Alert> : null}
        <div className={formActionsClass}>
          <Button type="button" disabled={working} onClick={onCancel}>{t("common.actions.cancel")}</Button>
          <Button type="submit" variant="primary" disabled={working}>
            {working ? t("common.actions.working") : t("accounts.sshTunnelPolicy.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
