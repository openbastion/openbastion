import { useEffect, useMemo, useState } from "react";
import { Account, ApiError, Page } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { AdminPage } from "../../shared/ui/AdminPage";
import { Notice } from "../../shared/Notice";
import { ReferenceMetric } from "../../shared/ui/ReferenceMetric";
import { ReferencePager } from "../../shared/ui/ReferencePager";
import { useRoutedView } from "../../shared/useRoutedView";
import { useAppTranslation } from "../../shared/i18n";
import { SimulatedAuditEvents } from "../mockup/SimulatedAuditEvents";
import { useCapabilities } from "../../shared/capabilities";
import { ActivityReport } from "./ActivityReport";
import { Button, Input, Label, Select, Tabs, TabsContent, TabsList, TabsTrigger, cn, dataTableClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { ChevronDown, Download, Search } from "@openbastion/icons";
import { countByKind, findingsFor } from "./posture";
import { auditCoverageClass, auditCoverageDetailClass, auditCoverageGridClass, auditCoverageItemClass, auditCoverageLabelClass, auditCoverageTrackClass, auditCoverageValueClass, auditJournalStateClass, auditPanelFootnoteClass, auditPanelNoteClass, auditPanelsClass, auditRecommendationClass, auditRecommendationsBadgeClass, auditRecommendationsClass, auditRecommendationsHeadingClass, auditRecommendationsLinkClass, auditRecommendationsStateClass } from "./audit-classes";
import { referenceMetricsClass, referenceMockTableBadgesClass, referenceMockTableClass, referencePanelClass, referenceSearchClass, referenceSelectClass, referenceSelectUnavailableClass, referenceTableClass, referenceTableToolbarClass, referenceTableWrapClass, referenceTabsClass, referenceToolbarActionClass, referenceUnavailableClass } from "../../shared/ui/reference-classes";

const frameworks = ["ISO 27001", "SOC 2", "NIS2"] as const;
const pageSize = 20;

// The reference screen ("Audit & conformité") shows the audit posture in one page: what the
// journal holds, how the controls are covered, what to fix, and the journal itself.
//
// The public API does not expose it all today, and this screen says so instead of showing
// plausible figures: GET /audit/events is documented but the Gateway does not route it, no route
// counts events or denied access, and no route publishes a retention policy. What is real here is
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
          <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("auditCompliance.journal.title")}>
            <div className={referenceTableToolbarClass}>
              <Label className={referenceSearchClass}>
                <Search size={15} aria-hidden="true" />
                <Input
                  type="search"
                  disabled
                  aria-label={t("auditCompliance.journal.searchAria")}
                  title={t("auditCompliance.journal.unavailable")}
                  placeholder={t("auditCompliance.journal.searchPlaceholder")}
                />
              </Label>
              <Label className={cn(referenceSelectClass, referenceSelectUnavailableClass)}>
                <Select disabled aria-label={t("auditCompliance.journal.period")} title={t("auditCompliance.journal.unavailable")}>
                  <option>{t("auditCompliance.journal.periodToday")}</option>
                </Select>
                <ChevronDown size={14} aria-hidden="true" />
              </Label>
              <Label className={cn(referenceSelectClass, referenceSelectUnavailableClass)}>
                <Select disabled aria-label={t("auditCompliance.journal.eventType")} title={t("auditCompliance.journal.unavailable")}>
                  <option>{t("auditCompliance.journal.allEvents")}</option>
                </Select>
                <ChevronDown size={14} aria-hidden="true" />
              </Label>
              <Button variant="ghost" className={referenceToolbarActionClass} disabled title={t("auditCompliance.journal.unavailable")}>
                <Download size={15} aria-hidden="true" />
                {t("auditCompliance.journal.export")}
              </Button>
            </div>
            <div className={cn(tableWrapClass, referenceTableWrapClass)}>
              <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass, referenceMockTableClass, referenceMockTableBadgesClass)}>
                <caption className={visuallyHiddenClass}>{t("auditCompliance.journal.title")}</caption>
                <thead>
                  <tr>
                    <th scope="col">{t("auditCompliance.journal.columns.timestamp")}</th>
                    <th scope="col">{t("auditCompliance.journal.columns.actor")}</th>
                    <th scope="col">{t("auditCompliance.journal.columns.event")}</th>
                    <th scope="col">{t("auditCompliance.journal.columns.resource")}</th>
                    <th scope="col">{t("auditCompliance.journal.columns.result")}</th>
                    <th scope="col"><span className={visuallyHiddenClass}>{t("auditCompliance.journal.columns.details")}</span></th>
                  </tr>
                </thead>
                <tbody>
                  <tr>
                    <td colSpan={6} className={auditJournalStateClass}>
                      <strong>{t("auditCompliance.journal.unavailableTitle")}</strong>
                      <p>{t("auditCompliance.journal.unavailable")}</p>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <ReferencePager page={1} pageSize={pageSize} totalItems={0} noun={t("auditCompliance.journal.noun")} onPage={() => undefined} />
          </section>
          <SimulatedAuditEvents />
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
