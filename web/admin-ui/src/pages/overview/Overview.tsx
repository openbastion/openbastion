import { OnBehalfNote } from "../sessions/OnBehalf";
import { useEffect, useMemo, useState } from "react";
import { Account, Page, Session } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useCapabilities } from "../../shared/capabilities";
import { AdminPage } from "../../shared/ui/AdminPage";
import { Button } from "../../shared/ui/Button";
import { StatusBadge } from "../../shared/ui/StatusBadge";
import { useAppTranslation } from "../../shared/i18n";
import { AccessControl as AccessControlIcon, ArrowRight, Metrics } from '@openbastion/icons';
import {
  activityPanelClass, approvalsPanelClass, contentGridClass, emptyIconClass, metricDetailClass, metricLabelClass,
  metricLinkClass, metricMarkClass, metricsClass, metricToneClass, metricToplineClass, metricUnavailableClass,
  metricValueClass, overviewPageClass, panelHeadingClass, panelNoteClass, panelTagClass, posturePanelClass,
  postureActionClass, postureDotClasses, postureHeadingClass, postureListClass, postureNoteClass, postureRowClass,
  postureTagClass, protocolClass, tableClass, tableStateClass, tableWrapClass, textLinkClass, unavailableStateClass,
  welcomeClass, welcomeCopyClass,
} from "./overview-classes";
import { isTlsPinned } from "../../shared/protocols";

type Widget<T> = { data?: Page<T>; error?: unknown; loading: boolean };

function Metric({
  label,
  value,
  detail,
  loading,
  error,
  tone = "blue",
  action,
}: {
  label: string;
  value?: number;
  detail: string;
  loading: boolean;
  error?: unknown;
  tone?: "blue" | "cyan" | "amber" | "violet";
  action?: { label: string; onClick: () => void };
}) {
  const { t } = useAppTranslation();
  return (
    <article className={metricToneClass(tone)}>
      <div className={metricToplineClass}>
        <p className={metricLabelClass}>{label}</p>
        <span className={metricMarkClass} aria-hidden="true" />
      </div>
      {loading ? <p className={metricValueClass} role="status">…</p>
        : error ? <p className={metricUnavailableClass}>{t("common.unavailable")}</p>
        : <p className={metricValueClass}>{value ?? "—"}</p>}
      <p className={metricDetailClass}>{error ? t("overview.apiUnavailable") : detail}</p>
      {action && !loading && !error ? (
        <Button variant="ghost" className={metricLinkClass} onClick={action.onClick}>
          {action.label}<ArrowRight size={15} />
        </Button>
      ) : null}
    </article>
  );
}

function formatTime(value: string | undefined, locale: string): string {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" });
}

// Operational dashboard: every number is derived from a public, permission-checked API response.
// The current API has no global active-session feed or time-series endpoint; the view states this
// instead of fabricating chart points, recent sessions, identities or risk scores.
export function Overview({ onNavigate }: { onNavigate?: (tab: "accounts" | "sessions" | "policies" | "security") => void } = {}) {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  // ADR-0131: without the right to list the vault's accounts, the inventory is not asked for and
  // its widgets say what is missing instead of showing the server's refusal.
  const capabilities = useCapabilities();
  const capabilitiesKnown = capabilities.status !== "loading";
  const mayList = capabilities.visible("accounts.list");
  const [accounts, setAccounts] = useState<Widget<Account>>({ loading: true });
  const [approvals, setApprovals] = useState<Widget<Session>>({ loading: true });
  const [refreshKey, setRefreshKey] = useState(0);

  useEffect(() => {
    let current = true;
    setAccounts({ loading: true });
    setApprovals({ loading: true });
    if (!capabilitiesKnown) return () => { current = false; };
    if (mayList) {
      api.request<Page<Account>>("GET", "/vault/accounts?page=1&pageSize=100")
        .then((data) => { if (current) setAccounts({ data, loading: false }); })
        .catch((error: unknown) => { if (current) setAccounts({ error, loading: false }); });
    } else {
      setAccounts({ error: new Error(t("capabilities.missing", { name: t("capabilities.names.accounts_list") })), loading: false });
    }
    api.request<Page<Session>>("GET", "/sessions?status=pending_approval&page=1&pageSize=100")
      .then((data) => { if (current) setApprovals({ data, loading: false }); })
      .catch((error: unknown) => { if (current) setApprovals({ error, loading: false }); });
    return () => { current = false; };
  }, [api, refreshKey, capabilitiesKnown, mayList, t]);

  const accountItems = accounts.data?.items ?? [];
  const rotationAttention = useMemo(() => accountItems.filter((account) =>
    Boolean(account.rotationOwedSince) || Boolean(account.rotationUnconfirmedSince) || (account.rotationFailures ?? 0) > 0 ||
    (account.rotationPolicy === "scheduled" && Boolean(account.nextRotationAt) && new Date(account.nextRotationAt!).getTime() < Date.now()),
  ).length, [accountItems]);
  const unpinnedTargets = useMemo(() => accountItems.filter((account) =>
    account.protocol === "ssh" ? !account.hostKeyFingerprint :
      isTlsPinned(account.protocol) ? !account.tlsCertificateSha256 : false,
  ).length, [accountItems]);

  const locale = i18n.language;
  const pendingItems = approvals.data?.items ?? [];

  return (
    <AdminPage
      className={overviewPageClass}
      title={t("overview.title")}
      subtitle={t("overview.hint")}
      actions={<Button variant="secondary" onClick={() => setRefreshKey((key) => key + 1)}>{t("overview.refresh")}</Button>}
    >
      <section className={welcomeClass} aria-label={t("overview.welcome.aria")}>
        <AccessControlIcon />
        <div className={welcomeCopyClass}>
          <h3>{t("overview.welcome.title")}</h3>
          <p>{t("overview.welcome.body")}</p>
        </div>
        {onNavigate ? <Button variant="ghost" className={metricLinkClass} onClick={() => onNavigate("policies")}>{t("overview.welcome.action")} <ArrowRight size={15} /></Button> : null}
      </section>

      <div data-slot="dashboard-metrics" className={metricsClass} role="group" aria-label={t("overview.metricsAria")}>
        <Metric label={t("overview.accounts.label")} value={accounts.data?.totalItems} detail={t("overview.accounts.detail")} loading={accounts.loading} error={accounts.error} tone="blue" action={onNavigate ? { label: t("overview.accounts.action"), onClick: () => onNavigate("accounts") } : undefined} />
        <Metric label={t("overview.approvals.label")} value={approvals.data?.totalItems} detail={t("overview.approvals.detail")} loading={approvals.loading} error={approvals.error} tone="cyan" action={onNavigate ? { label: t("overview.approvals.action"), onClick: () => onNavigate("sessions") } : undefined} />
        <Metric label={t("overview.rotations.label")} value={rotationAttention} detail={t("overview.rotations.detail")} loading={accounts.loading} error={accounts.error} tone="amber" action={onNavigate ? { label: t("overview.accounts.action"), onClick: () => onNavigate("accounts") } : undefined} />
        <Metric label={t("overview.unpinned.label")} value={unpinnedTargets} detail={t("overview.unpinned.detail")} loading={accounts.loading} error={accounts.error} tone="violet" action={onNavigate ? { label: t("overview.security.action"), onClick: () => onNavigate("security") } : undefined} />
      </div>

      <div className={contentGridClass}>
        <section className={activityPanelClass} aria-labelledby="dashboard-activity-title">
          <div className={panelHeadingClass}>
            <div>
              <h3 id="dashboard-activity-title">{t("overview.activity.title")}</h3>
              <p>{t("overview.activity.subtitle")}</p>
            </div>
            <span className={panelTagClass}>{t("overview.activity.tag")}</span>
          </div>
          <div className={unavailableStateClass}>
            <span className={emptyIconClass}><Metrics size={18} /></span>
            <strong>{t("overview.activity.unavailableTitle")}</strong>
            <p>{t("overview.activity.unavailableBody")}</p>
          </div>
        </section>

        <section className={posturePanelClass} aria-labelledby="dashboard-posture-title">
          <div className={postureHeadingClass}>
            <div>
              <h3 id="dashboard-posture-title">{t("overview.posture.title")}</h3>
              <p>{t("overview.posture.subtitle")}</p>
            </div>
            <span className={postureTagClass}>{t("overview.posture.tag")}</span>
          </div>
          <div className={postureListClass}>
            <div className={postureRowClass}>
              <span><i className={postureDotClasses.blue} />{t("overview.posture.accounts")}</span>
              <strong>{accounts.loading ? "…" : accounts.error ? "—" : accounts.data?.totalItems ?? 0}</strong>
            </div>
            <div className={postureRowClass}>
              <span><i className={postureDotClasses.amber} />{t("overview.posture.rotations")}</span>
              <strong>{accounts.loading ? "…" : accounts.error ? "—" : rotationAttention}</strong>
            </div>
            <div className={postureRowClass}>
              <span><i className={postureDotClasses.violet} />{t("overview.posture.unpinned")}</span>
              <strong>{accounts.loading ? "…" : accounts.error ? "—" : unpinnedTargets}</strong>
            </div>
          </div>
          {accounts.data && accounts.data.totalItems > accountItems.length ? (
            <p className={postureNoteClass}>{t("overview.scope.rotationNote", { loaded: accountItems.length, total: accounts.data.totalItems })}</p>
          ) : null}
          {onNavigate ? <Button variant="ghost" className={postureActionClass} onClick={() => onNavigate("security")}>{t("overview.posture.action")} <ArrowRight size={15} /></Button> : null}
        </section>
      </div>

      <section className={approvalsPanelClass} aria-labelledby="dashboard-approvals-title">
        <div className={panelHeadingClass}>
          <div>
            <h3 id="dashboard-approvals-title">{t("overview.recent.title")}</h3>
            <p>{t("overview.recent.subtitle")}</p>
          </div>
          {onNavigate ? <Button variant="ghost" className={textLinkClass} onClick={() => onNavigate("sessions")}>{t("overview.recent.action")} <ArrowRight size={15} /></Button> : null}
        </div>
        {approvals.loading ? <p className={tableStateClass} role="status">{t("common.loading")}</p> : null}
        {approvals.error ? <p className={tableStateClass} role="alert">{t("overview.apiUnavailable")}</p> : null}
        {!approvals.loading && !approvals.error && pendingItems.length === 0 ? <p className={tableStateClass}>{t("overview.recent.empty")}</p> : null}
        {!approvals.loading && !approvals.error && pendingItems.length > 0 ? (
          <div className={tableWrapClass}>
            <table className={tableClass}>
              <thead><tr>
                <th>{t("overview.recent.requester")}</th><th>{t("overview.recent.account")}</th><th>{t("overview.recent.protocol")}</th><th>{t("overview.recent.started")}</th><th>{t("overview.recent.status")}</th>
              </tr></thead>
              <tbody>{pendingItems.slice(0, 5).map((session) => (
                <tr key={session.id}>
                  <td><strong>{session.requestedBy}</strong><small>{session.id}</small><OnBehalfNote session={session} /></td>
                  <td>{session.privilegedAccountId}</td>
                  <td><span className={protocolClass}>{session.protocol.toUpperCase()}</span></td>
                  <td><time dateTime={session.createdAt}>{formatTime(session.createdAt, locale)}</time></td>
                  <td><StatusBadge status={session.status} /></td>
                </tr>
              ))}</tbody>
            </table>
          </div>
        ) : null}
        {approvals.data?.truncated ? <p className={panelNoteClass}>{t("overview.scope.truncated")}</p> : null}
      </section>
    </AdminPage>
  );
}
