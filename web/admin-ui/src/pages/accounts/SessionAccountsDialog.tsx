import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, formActionsClass } from "@openbastion/ui";
import { ApiError, accountPath, type Account, type SessionAccount, type SessionAccounts } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { Modal } from "../../shared/ui/Modal";
import { useAppTranslation } from "../../shared/i18n";
import { accountDialogFormClass } from "./account-dialog-classes";

const factClass = "text-fg-secondary text-[0.88rem]";
const reasons = ["unreachable", "refused", "sessions_remain", "objects_elsewhere"] as const;

// The accounts a creator made on its database and that are there, or may be (ADR-0240 §13): whose
// session each is for, and why one that should be gone is not. Nothing is removed from here: the Vault
// tries again by itself.
export function SessionAccountsDialog({ account, onClose }: { account: Account; onClose: () => void }) {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  const [made, setMade] = useState<SessionAccounts>();
  const [error, setError] = useState<unknown>();
  const [loading, setLoading] = useState(true);
  const asked = useRef(0);

  const load = useCallback(async () => {
    const turn = ++asked.current;
    setLoading(true);
    try {
      const got = await api.request<SessionAccounts>("GET", `${accountPath(account.id)}/session-accounts`);
      if (turn === asked.current) { setMade(got); setError(undefined); }
    } catch (err) {
      if (turn === asked.current) { setMade(undefined); setError(err); }
    } finally {
      if (turn === asked.current) setLoading(false);
    }
  }, [api, account.id]);
  useEffect(() => { void load(); return () => { asked.current++; }; }, [load]);

  const when = (at: string) => new Date(at).toLocaleString(i18n.language);
  const why = (one: SessionAccount) => {
    const known = reasons.find((r) => r === one.reason);
    return known ? t(`accounts.sessionAccounts.reasons.${known}`) : one.reason;
  };
  const stuck = made?.items.filter((one) => one.state === "removing" && one.reason).length ?? 0;
  const title = t("accounts.sessionAccounts.title", { id: account.id });
  return (
    <Modal open onOpenChange={(open) => { if (!open) onClose(); }} title={title} description={t("accounts.sessionAccounts.description")}>
      <div className={accountDialogFormClass} aria-busy={loading}>
        {error ? <Alert tone="danger">{error instanceof ApiError ? `${error.status} — ${error.message}` : String((error as Error)?.message ?? error)}</Alert> : null}
        {made && stuck >= made.maxPendingRemovals ? <Alert tone="danger">{t("accounts.sessionAccounts.blocked", { max: made.maxPendingRemovals })}</Alert> : null}
        {made && made.items.length === 0 ? <p className="m-0">{t("accounts.sessionAccounts.empty")}</p> : null}
        {made && made.items.length > 0 ? (
          <ul className="grid gap-[var(--ob-space-2)] m-0 p-0 list-none" aria-label={title}>
            {made.items.map((one) => (
              <li key={one.role} className="grid gap-[0.25rem] p-[var(--ob-space-3)] border border-edge rounded-[0.5rem] [overflow-wrap:anywhere]">
                <div className="flex flex-wrap items-center gap-[var(--ob-space-2)]">
                  <code className="font-[600]">{one.role}</code>
                  <Badge tone={one.reason ? "danger" : one.state === "active" ? "info" : "neutral"}>{t(`accounts.sessionAccounts.states.${one.reason ? "stuck" : one.state}`)}</Badge>
                </div>
                {one.reason ? <strong className="font-[550]">{why(one)}</strong> : null}
                {one.removingSince ? <span className={factClass}>{t("accounts.sessionAccounts.since", { when: when(one.removingSince), count: one.attempts ?? 0 })}</span> : null}
                <span className={factClass}>{t("accounts.sessionAccounts.session", { session: one.sessionId, operator: one.operatorId })}</span>
                <span className={factClass}>{t("accounts.sessionAccounts.ends", { when: when(one.sessionEndsAt), profile: one.profile })}</span>
              </li>
            ))}
          </ul>
        ) : null}
        {made && made.totalItems > made.items.length ? <p className="m-0">{t("accounts.sessionAccounts.more", { shown: made.items.length, total: made.totalItems })}</p> : null}
        <div className={formActionsClass}>
          <Button type="button" disabled={loading} onClick={() => void load()}>{t("accounts.sessionAccounts.refresh")}</Button>
          <Button type="button" onClick={onClose}>{t("accounts.sessionAccounts.close")}</Button>
        </div>
      </div>
    </Modal>
  );
}
