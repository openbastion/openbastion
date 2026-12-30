import { FormEvent, useState } from "react";
import { Alert, Button, Checkbox, FormField, Input, Label, Textarea, formActionsClass } from "@openbastion/ui";
import { ApiError, type Account } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { useAppTranslation } from "../../shared/i18n";
import { accountDialogFormClass } from "./account-dialog-classes";
import { creatorScript } from "./creatorScript";

const refusals = ["version", "creator_too_powerful", "creator_cannot_create", "creator_other_roles", "profile_missing", "profile_can_log_in", "profile_not_administered", "profile_too_powerful"] as const;

// Makes a PostgreSQL account the creator of an account for each connection (ADR-0240), or changes the
// profile of one that is. The Vault asks the database first; there is no way back to a shared account.
export function DatabaseIdentityDialog({ account, onSave, onCancel }: { account: Account; onSave: (profile: string) => Promise<void>; onCancel: () => void }) {
  const { t } = useAppTranslation();
  const already = account.databaseIdentity === "per_session";
  const [profile, setProfile] = useState(account.databaseProfile ?? "");
  const [forGood, setForGood] = useState(already);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState<unknown>();
  const [copied, setCopied] = useState<boolean>();
  const script = creatorScript({ creator: account.username, profile, database: account.databaseName ?? "" }, {
    read: t("accounts.databaseIdentity.script.read"), profile: t("accounts.databaseIdentity.script.profile"),
    rights: t("accounts.databaseIdentity.script.rights"), creator: t("accounts.databaseIdentity.script.creator"),
  });

  // The Vault says what to correct by a code between parentheses, then in English.
  function explain(err: unknown): string {
    const message = err instanceof Error ? err.message : String(err);
    const reason = refusals.find((r) => message.includes(`(${r})`));
    const text = err instanceof ApiError ? `${err.status} — ${message}` : message;
    return reason ? `${t(`accounts.databaseIdentity.refusals.${reason}`)} (${text})` : text;
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!forGood || working || !profile) return;
    setWorking(true);
    setError(undefined);
    try {
      await onSave(profile);
      onCancel();
    } catch (err) {
      setError(err);
    } finally {
      setWorking(false);
    }
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(script ?? "");
      setCopied(true);
    } catch {
      setCopied(false); // no clipboard here, or refused: the script can still be selected
    }
  }

  const title = t(already ? "accounts.databaseIdentity.changeTitle" : "accounts.databaseIdentity.title", { id: account.id });
  return (
    <Modal open onOpenChange={(open) => { if (!open && !working) onCancel(); }} title={title} description={t("accounts.databaseIdentity.description")}>
      <form className={accountDialogFormClass} onSubmit={(event) => void submit(event)} aria-label={title}>
        <FormField id="database-profile" label={t("accounts.databaseIdentity.profile")} required>
          <Input value={profile} onChange={(e) => { setProfile(e.target.value); setCopied(undefined); }} maxLength={63} autoComplete="off" spellCheck={false} />
        </FormField>
        {script ? (
          <>
            <FormField id="database-creator-script" label={t("accounts.databaseIdentity.script.label")}>
              <Textarea className="font-mono text-[0.8rem]" value={script} readOnly rows={12} spellCheck={false} />
            </FormField>
            <Button type="button" onClick={() => void copy()}>{t("accounts.databaseIdentity.script.copy")}</Button>
            {copied === true ? <Alert tone="success">{t("accounts.databaseIdentity.script.copied")}</Alert> : null}
            {copied === false ? <Alert tone="danger">{t("accounts.databaseIdentity.script.copyFailed")}</Alert> : null}
          </>
        ) : null}
        <p className="m-0 text-fg-secondary text-[0.88rem]">{t("accounts.databaseIdentity.checked")}</p>
        {already ? null : (
          <>
            <Alert tone="warning">{t("accounts.databaseIdentity.warning", { user: account.username })}</Alert>
            <Label className="check">
              <Checkbox checked={forGood} onChange={(e) => setForGood(e.target.checked)} />
              {t("accounts.databaseIdentity.forGood")}
            </Label>
          </>
        )}
        {error ? <Alert tone="danger">{explain(error)}</Alert> : null}
        <div className={formActionsClass}>
          <Button type="button" disabled={working} onClick={onCancel}>{t("common.actions.cancel")}</Button>
          <Button type="submit" variant={already ? "primary" : "danger"} disabled={working || !forGood || !profile}>
            {working ? t("common.actions.working") : t(already ? "accounts.databaseIdentity.change" : "accounts.databaseIdentity.confirm")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
