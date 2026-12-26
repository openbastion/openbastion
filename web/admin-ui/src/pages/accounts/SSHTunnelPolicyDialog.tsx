import { FormEvent, useRef, useState } from "react";
import { Alert, Button, Input, Label, formActionsClass, hintClass } from "@openbastion/ui";
import { Account, SSHTunnelPolicy } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { accountDialogFormClass } from "./account-dialog-classes";
import { useAppTranslation } from "../../shared/i18n";

type Destination = SSHTunnelPolicy["destinations"][number];
// `key` is React's only: neither the host, which changes at each letter typed, nor the index, which
// shifts when a row is removed, can identify a row. It never leaves this dialog.
type Row = Destination & { key: number };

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
  const nextKey = useRef(0);
  const newRow = ({ host, port }: Destination): Row => ({ key: nextKey.current++, host, port });
  const [rows, setRows] = useState<Row[]>(() => (account.sshTunnelPolicy?.destinations ?? []).map(newRow));
  const [working, setWorking] = useState(false);
  const [validationError, setValidationError] = useState<string>();

  function update(key: number, patch: Partial<Destination>) {
    setRows((current) => current.map((row) => row.key === key ? { ...row, ...patch } : row));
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
    void save({ destinations: rows.map(({ host, port }) => ({ host, port })) });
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
          {rows.length === 0 ? <p>{t("accounts.sshTunnelPolicy.empty")}</p> : null}
          {rows.map((row) => (
            <div className="ssh-tunnel-destination" key={row.key}>
              <Label>
                {t("accounts.sshTunnelPolicy.host")}
                <Input
                  value={row.host}
                  autoComplete="off"
                  spellCheck={false}
                  required
                  maxLength={253}
                  onChange={(event) => update(row.key, { host: event.target.value })}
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
                  value={String(row.port)}
                  onChange={(event) => update(row.key, { port: Number(event.target.value) })}
                  aria-label={t("accounts.sshTunnelPolicy.port")}
                />
              </Label>
              <Button type="button" variant="secondary" disabled={working} onClick={() => setRows((current) => current.filter(({ key }) => key !== row.key))}>
                {t("accounts.sshTunnelPolicy.remove")}
              </Button>
            </div>
          ))}
          <Button
            type="button"
            variant="secondary"
            disabled={working || rows.length >= 32}
            onClick={() => { const row = newRow({ host: "", port: 22 }); setRows((current) => [...current, row]); setValidationError(undefined); }}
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
