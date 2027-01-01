import { useEffect, useMemo, useState } from "react";
import { Account, ApiError, Page } from "../../shared/api";
import { Notice } from "../../shared/Notice";
import { useSignedIn } from "../../shared/session";
import { AdminPage } from "../../shared/ui/AdminPage";
import { Badge } from "../../shared/ui/Badge";
import { useAppTranslation } from "../../shared/i18n";
import type { TFunction } from "i18next";
import { securityFindingClass, securityFindingIdClass, securityFindingTargetClass, securityFindingsClass, securityFindingTitleClass, securityLimitationsClass, securityReasonsClass } from "./security-classes";
import { emptyStateClass, hintClass, noteClass, panelClass, sectionHeadingClass, statCardClass, statDetailClass, statGridClass, statLabelClass, statTotalClass, statValueClass, surfaceClass } from "@openbastion/ui";
import { isTlsPinned } from "../../shared/protocols";

// `rotation` marks the reasons that concern a rotation: the "rotations in anomaly" counter reads
// that flag instead of searching a translated sentence, which a translation would break.
type Reason = { text: string; rotation: boolean };
type Finding = { account: Account; reasons: Reason[] };

function findingsFor(accounts: Account[], now: number, t: TFunction): Finding[] {
  return accounts.flatMap((account) => {
    const reasons: Reason[] = [];
    const protocol = account.protocol.toLowerCase();
    if (protocol === "ssh" && !account.hostKeyFingerprint) {
      reasons.push({ text: t("security.reasons.hostKey"), rotation: false });
    }
    if (isTlsPinned(protocol) && (!account.tlsCertificateSha256 || !account.targetDomain)) {
      reasons.push({ text: t("security.reasons.tls"), rotation: false });
    }
    if (account.rotationOwedSince) {
      reasons.push({ text: t("security.reasons.rotationOwed"), rotation: true });
    }
    if (account.rotationUnconfirmedSince) {
      reasons.push({ text: t("security.reasons.rotationUnconfirmed"), rotation: true });
    }
    if ((account.rotationFailures ?? 0) > 0) {
      reasons.push({ text: t("security.reasons.rotationFailures", { count: account.rotationFailures }), rotation: true });
    }
    if (account.rotationPolicy === "scheduled" && account.nextRotationAt && Date.parse(account.nextRotationAt) <= now) {
      reasons.push({ text: t("security.reasons.rotationOverdue"), rotation: true });
    }
    return reasons.length ? [{ account, reasons }] : [];
  });
}

// This view reports concrete account metadata only. It deliberately has no aggregate risk score,
// no audit feed (GET /audit/events has its own permission, ADR-0212), and no claim of full coverage
// when the public Vault page is truncated by pagination.
export function SecurityCenter() {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const [data, setData] = useState<Page<Account>>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>();

  useEffect(() => {
    let current = true;
    setLoading(true);
    api.request<Page<Account>>("GET", "/vault/accounts?page=1&pageSize=100")
      .then((result) => { if (current) { setData(result); setError(undefined); } })
      .catch((reason: unknown) => { if (current) setError(reason); })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [api]);

  const findings = useMemo(() => findingsFor(data?.items ?? [], Date.now(), t), [data, t]);
  const incomplete = Boolean(data && data.totalItems > data.items.length);

  return (
    <AdminPage title={t("security.title")} hints={[t("security.hint")]}>
      <Notice error={error instanceof ApiError ? `${error.status} — ${error.message}` : error ? String((error as Error)?.message ?? error) : undefined} />
      {loading ? <p data-slot="empty-state" className={emptyStateClass} role="status">{t("security.analysing")}</p> : null}
      {!loading && data ? (
        <>
          <div className={statGridClass} role="group" aria-label={t("security.metricsAria")}>
            <article className={statCardClass}>
              <p className={statLabelClass}>{t("security.examined.label")}</p>
              <p className={statValueClass}>{data.items.length}<span className={statTotalClass}> / {data.totalItems}</span></p>
              <p className={statDetailClass}>{incomplete ? t("security.examined.partial") : t("security.examined.complete")}</p>
            </article>
            <article className={statCardClass}>
              <p className={statLabelClass}>{t("security.toFix.label")}</p>
              <p className={statValueClass}>{findings.length}</p>
              <p className={statDetailClass}>{t("security.toFix.detail")}</p>
            </article>
            <article className={statCardClass}>
              <p className={statLabelClass}>{t("security.rotation.label")}</p>
              <p className={statValueClass}>{findings.filter((finding) => finding.reasons.some((reason) => reason.rotation)).length}</p>
              <p className={statDetailClass}>{t("security.rotation.detail")}</p>
            </article>
          </div>
          <section className={`${surfaceClass} ${panelClass}`} aria-labelledby="security-findings-title">
            <div data-slot="section-heading" className={sectionHeadingClass}>
              <div>
                <h3 id="security-findings-title">{t("security.findings.title")}</h3>
                <p data-slot="hint" className={hintClass}>{t("security.findings.hint")}</p>
              </div>
              <Badge>{t("security.findings.count", { count: findings.length })}</Badge>
            </div>
            {findings.length ? (
              <ul className={securityFindingsClass}>
                {findings.map(({ account, reasons }) => (
                  <li key={account.id} className={securityFindingClass}>
                    <div className={securityFindingTitleClass}>
                      <strong>{account.name || account.id}</strong>
                      <code className={securityFindingIdClass}>{account.id}</code>
                    </div>
                    <p className={securityFindingTargetClass}>{account.protocol.toUpperCase()} · {account.targetHost}{account.site ? ` · ${t("sites.ofAccount", { site: account.site })}` : ""}</p>
                    <ul className={securityReasonsClass}>{reasons.map((reason) => <li key={reason.text}>{reason.text}</li>)}</ul>
                  </li>
                ))}
              </ul>
            ) : <p data-slot="empty-state" className={emptyStateClass}>{t("security.findings.none")}</p>}
          </section>
          {incomplete ? <p className={noteClass} role="note">{t("security.incomplete", { loaded: data.items.length, total: data.totalItems })}</p> : null}
          <section className={`${surfaceClass} ${panelClass} ${securityLimitationsClass}`}>
            <h3>{t("security.limitations.title")}</h3>
            <p>{t("security.limitations.body")}</p>
          </section>
        </>
      ) : null}
      {!loading && !data && !error ? <p data-slot="empty-state" className={emptyStateClass}>{t("security.noData")}</p> : null}
    </AdminPage>
  );
}
