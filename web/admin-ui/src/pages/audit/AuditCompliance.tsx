import { useEffect, useMemo, useState } from "react";
import { Account, ApiError, Page } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { AdminPage } from "../../shared/ui/AdminPage";
import { Notice } from "../../shared/Notice";
import { ReferenceMetric } from "../../shared/ui/ReferenceMetric";
import { useRoutedView } from "../../shared/useRoutedView";
import { useAppTranslation } from "../../shared/i18n";
import { useCapabilities } from "../../shared/capabilities";
import { ActivityReport } from "./ActivityReport";
import { AuditJournal } from "./AuditJournal";
import { Button, Tabs, TabsContent, TabsList, TabsTrigger, cn, surfaceClass } from "@openbastion/ui";
import { Download } from "@openbastion/icons";
import { countByKind, findingsFor } from "./posture";
import { auditCoverageClass, auditCoverageDetailClass, auditCoverageGridClass, auditCoverageItemClass, auditCoverageLabelClass, auditCoverageTrackClass, auditCoverageValueClass, auditPanelFootnoteClass, auditPanelNoteClass, auditPanelsClass, auditRecommendationClass, auditRecommendationsBadgeClass, auditRecommendationsClass, auditRecommendationsHeadingClass, auditRecommendationsLinkClass, auditRecommendationsStateClass } from "./audit-classes";
import { referenceMetricsClass, referencePanelClass, referenceTabsClass, referenceUnavailableClass } from "../../shared/ui/reference-classes";

const frameworks = ["ISO 27001", "SOC 2", "NIS2"] as const;

// The reference screen ("Audit & conformité") shows the audit posture in one page: what the
// journal holds, how the controls are covered, what to fix, and the journal itself.
//
// The public API does not expose it all today, and this screen says so instead of showing
// plausible figures: no route counts events or denied access, and no route publishes a retention
// policy. What is real here is the journal (AuditJournal, ADR-0212), the report (ADR-0160),
// the recording guarantee (every admitted session is recorded or refused, ADR-0008) and the
// configuration signals computed from the accounts the Vault returns.
export type View = "journal" | "reports" | "evidence" | "retention";

export function AuditCompliance({
  onNavigate,
  view: routedView,
  onViewChange,
}: {
  onNavigate?: (tab: "accounts" | "sessions") => void;
  // ADR-0137: when the application gives them, the tab is the address (`/audit/<view>`).
  view?: View;
  onViewChange?: (view: View) => void;
} = {}) {
  const [view, setView] = useRoutedView<View>("journal", routedView, onViewChange);
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const { can } = useCapabilities();
  const [data, setData] = useState<Page<Account>>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>();

  useEffect(() => {
    let current = true;
    setLoading(true);
    api.request<Page<Account>>("GET", "/vault/accounts?page=1&pageSize=100")
      .then((result) => { if (current) { setData(result); setError(undefined); } })
      .catch((reason: unknown) => { if (current) { setData(undefined); setError(reason); } })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [api]);

  const findings = useMemo(() => findingsFor(data?.items ?? [], Date.now(), t), [data, t]);
  const counts = countByKind(findings);
  const recommendationCount = Number(counts.unpinned > 0) + Number(counts.rotation > 0);

  return (
    <AdminPage
      title={t("auditCompliance.title")}
      subtitle={t("auditCompliance.subtitle")}
      actions={
        // The privileged-activity report is the one report the API produces (ADR-0160): the
        // button opens its tab, for those whose policies grant it.
        <Button
          type="button"
          variant="primary"
          disabled={!can("audit.activityReport")}
          title={can("audit.activityReport") ? undefined : t("auditCompliance.report.unavailable")}
          onClick={() => setView("reports")}
        >
          <Download size={16} aria-hidden="true" />
          {t("auditCompliance.report.label")}
        </Button>
      }
      hints={[t("auditCompliance.hint")]}
    >
      <Notice
        error={error instanceof ApiError ? `${error.status} — ${error.message}` : error ? String((error as Error)?.message ?? error) : undefined}
      />

      <div data-slot="reference-metrics" className={referenceMetricsClass} role="group" aria-label={t("auditCompliance.metricsAria")}>
        <ReferenceMetric
          size="compact"
          label={t("auditCompliance.metrics.events")}
          detail={t("auditCompliance.metrics.eventsDetail")}
        />
        <ReferenceMetric
          size="compact"
          label={t("auditCompliance.metrics.recorded")}
          value={t("auditCompliance.metrics.recordedValue")}
          detail={t("auditCompliance.metrics.recordedDetail")}
        />
        <ReferenceMetric
          size="compact"
          label={t("auditCompliance.metrics.denied")}
          detail={t("auditCompliance.metrics.deniedDetail")}
        />
        <ReferenceMetric
          size="compact"
          label={t("auditCompliance.metrics.retention")}
          detail={t("auditCompliance.metrics.retentionDetail")}
        />
      </div>

      <div className={auditPanelsClass}>
        <section className={cn(surfaceClass, referencePanelClass, auditCoverageClass)} aria-labelledby="audit-coverage-title">
          <h3 id="audit-coverage-title">{t("auditCompliance.coverage.title")}</h3>
          <p className={auditPanelNoteClass}>{t("auditCompliance.coverage.note")}</p>
          <div className={auditCoverageGridClass}>
            {frameworks.map((framework) => (
              <div className={auditCoverageItemClass} key={framework}>
                <span className={auditCoverageLabelClass}>{framework}</span>
                <span className={auditCoverageValueClass}>—</span>
                <span className={auditCoverageTrackClass} aria-hidden="true" />
                <span className={auditCoverageDetailClass}>{t("auditCompliance.coverage.notEvaluated")}</span>
              </div>
            ))}
          </div>
          <p className={auditPanelFootnoteClass}>{t("auditCompliance.coverage.unavailable")}</p>
        </section>

        <section className={auditRecommendationsClass} aria-labelledby="audit-recommendations-title">
          <div className={auditRecommendationsHeadingClass}>
            <h3 id="audit-recommendations-title">{t("auditCompliance.recommendations.title")}</h3>
            <span className={auditRecommendationsBadgeClass}>{String(recommendationCount).padStart(2, "0")}</span>
          </div>
          {loading ? <p className={auditRecommendationsStateClass} role="status">{t("common.loading")}</p> : null}
          {!loading && findings.length === 0 ? (
            <p className={auditRecommendationsStateClass}>{error ? t("auditCompliance.recommendations.unavailable") : t("auditCompliance.recommendations.none")}</p>
          ) : null}
          {!loading && counts.unpinned > 0 ? (
            <div className={auditRecommendationClass}>
              <strong>{t("auditCompliance.recommendations.unpinned", { count: counts.unpinned })}</strong>
              <span>{t("auditCompliance.recommendations.unpinnedDetail")}</span>
            </div>
          ) : null}
          {!loading && counts.rotation > 0 ? (
            <div className={auditRecommendationClass}>
              <strong>{t("auditCompliance.recommendations.rotation", { count: counts.rotation })}</strong>
              <span>{t("auditCompliance.recommendations.rotationDetail")}</span>
            </div>
          ) : null}
          {onNavigate ? (
            <Button variant="ghost" className={auditRecommendationsLinkClass} onClick={() => onNavigate("accounts")}>
              {t("auditCompliance.recommendations.action")} <span aria-hidden="true">→</span>
            </Button>
          ) : null}
        </section>
      </div>

      <Tabs value={view} onValueChange={(next) => setView(next as View)} className={referenceTabsClass}>
        <TabsList aria-label={t("auditCompliance.tabsAria")}>
          <TabsTrigger value="journal">{t("auditCompliance.tabs.journal")}</TabsTrigger>
          <TabsTrigger value="reports">{t("auditCompliance.tabs.reports")}</TabsTrigger>
          <TabsTrigger value="evidence">{t("auditCompliance.tabs.evidence")}</TabsTrigger>
          <TabsTrigger value="retention">{t("auditCompliance.tabs.retention")}</TabsTrigger>
        </TabsList>

        <TabsContent value="journal">
          <AuditJournal />
        </TabsContent>

        <TabsContent value="reports">
          <ActivityReport />
        </TabsContent>

        <TabsContent value="evidence">
          <section className={cn(surfaceClass, referencePanelClass, referenceUnavailableClass)} aria-label={t("auditCompliance.tabs.evidence")}>
            <h3>{t("auditCompliance.evidence.title")}</h3>
            <p>{t("auditCompliance.evidence.body")}</p>
            {onNavigate
              ? <Button onClick={() => onNavigate("sessions")}>{t("auditCompliance.evidence.action")}</Button>
              : null}
          </section>
        </TabsContent>

        <TabsContent value="retention">
          <section className={cn(surfaceClass, referencePanelClass, referenceUnavailableClass)} aria-label={t("auditCompliance.tabs.retention")}>
            <h3>{t("auditCompliance.retention.title")}</h3>
            <p>{t("auditCompliance.retention.body")}</p>
          </section>
        </TabsContent>
      </Tabs>
    </AdminPage>
  );
}
