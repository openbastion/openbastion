import { useEffect, useState } from "react";
import { Select, Tabs, TabsContent, TabsList, TabsTrigger, cn } from "@openbastion/ui";
import { ChevronDown, Search } from "@openbastion/icons";
import { Account, ApiError, Page } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { Notice } from "../../shared/Notice";
import { AdminPage } from "../../shared/ui/AdminPage";
import { Button } from "../../shared/ui/Button";
import { ReferenceMetric } from "../../shared/ui/ReferenceMetric";
import { ReferenceCard, ReferenceFact, ReferenceFacts, ReferenceState } from "../../shared/ui/ReferenceCard";
import { useAppTranslation } from "../../shared/i18n";
import { useCapabilities } from "../../shared/capabilities";
import { useRoutedView } from "../../shared/useRoutedView";
import { SitesPanel } from "./SitesPanel";
import { HostsPanel } from "./HostsPanel";
import { HostEventsPanel } from "./HostEventsPanel";
import { clusterHealthClass, clusterHealthHeadClass, clusterHealthLatencyClass, clusterHealthRowClass, clusterHealthTrackClass, infrastructureConnectorsClass, infrastructureMetricsClass, infrastructurePanelsClass, infrastructureTableClass, infrastructureTableEmptyClass, topologyBranchClass, topologyFlowClass, topologyLinkClass, topologyNodeBastionClass, topologyNodeClass, topologyNodeTargetClass, topologyTargetsClass } from "./infrastructure-classes";
import { referenceCardInsetHeadAndFootClass, referenceInlineNoteClass, referenceLinkButtonClass, referenceMetricsClass, referenceSelectClass, referenceSelectUnavailableClass, referenceTableClass, referenceTableNarrowClass, referenceTableWrapClass, referenceTabsClass } from "../../shared/ui/reference-classes";

// Infrastructure (docs/ui/reference-screens/openbastion-infrastructure.svg). The Vault is the only
// system of this deployment the public API describes: the resource count and the topology's
// target side come from GET /vault/accounts. Connectors, cluster health and availability have no
// public route today, so their cards keep the reference's shape and name what is missing instead
// of showing plausible figures. The remote sites (ADR-0250) and the monitored
// hosts (ADR-0251) have their own tabs and their own routes.
export type InfrastructureView = "overview" | "sites" | "hosts" | "hostEvents";

export function Infrastructure({ onNavigate, view: routedView, onViewChange }: { onNavigate?: (tab: "accounts") => void; view?: InfrastructureView; onViewChange?: (view: InfrastructureView) => void } = {}) {
  const { t } = useAppTranslation();
  const { visible } = useCapabilities();
  const [view, setView] = useRoutedView<InfrastructureView>("overview", routedView, onViewChange);
  const { api } = useSignedIn();
  const [data, setData] = useState<Page<Account>>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>();

  useEffect(() => {
    if (view !== "overview") return;
    let current = true;
    setLoading(true);
    api.request<Page<Account>>("GET", "/vault/accounts?page=1&pageSize=1")
      .then((result) => { if (current) { setData(result); setError(undefined); } })
      .catch((reason: unknown) => { if (current) { setData(undefined); setError(reason); } })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [api, view]);

  const unavailable = t("common.noApiContract");
  const targets = ["cloud", "kubernetes", "onPremise"] as const;

  return (
    <AdminPage
      title={t("infrastructure.title")}
      subtitle={t("infrastructure.subtitle")}
      actions={
        <Button variant="primary" onClick={onNavigate ? () => onNavigate("accounts") : undefined}>
          <Search size={16} aria-hidden="true" />
          {t("infrastructure.discover")}
        </Button>
      }
    >
      <Tabs value={view} onValueChange={(next) => setView(next as InfrastructureView)} className={referenceTabsClass}>
      <TabsList aria-label={t("infrastructure.tabsAria")}>
        <TabsTrigger value="overview">{t("infrastructure.tabs.overview")}</TabsTrigger>
        {visible("sites.read") ? <TabsTrigger value="sites">{t("infrastructure.tabs.sites")}</TabsTrigger> : null}
        {visible("hosts.read") ? <TabsTrigger value="hosts">{t("infrastructure.tabs.hosts")}</TabsTrigger> : null}
        {visible("hosts.telemetry") ? <TabsTrigger value="hostEvents">{t("infrastructure.tabs.hostEvents")}</TabsTrigger> : null}
      </TabsList>
      <TabsContent value="sites"><SitesPanel /></TabsContent>
      <TabsContent value="hosts"><HostsPanel /></TabsContent>
      <TabsContent value="hostEvents"><HostEventsPanel /></TabsContent>
      <TabsContent value="overview">
      <Notice
        error={error instanceof ApiError ? `${error.status} — ${error.message}` : error ? String((error as Error)?.message ?? error) : undefined}
      />

      <div data-slot="reference-metrics" className={cn(referenceMetricsClass, infrastructureMetricsClass)} role="group" aria-label={t("infrastructure.metricsAria")}>
        <ReferenceMetric
          label={t("infrastructure.metrics.resources")}
          value={data?.totalItems}
          loading={loading}
          detail={t("infrastructure.metrics.resourcesDetail")}
        />
        <ReferenceMetric label={t("infrastructure.metrics.connectors")} detail={t("infrastructure.metrics.connectorsDetail")} />
        <ReferenceMetric label={t("infrastructure.metrics.bastions")} detail={t("infrastructure.metrics.bastionsDetail")} />
        <ReferenceMetric label={t("infrastructure.metrics.availability")} detail={t("infrastructure.metrics.availabilityDetail")} />
      </div>

      <div className={infrastructurePanelsClass}>
        <ReferenceCard
          title={t("infrastructure.topology.title")}
          subtitle={t("infrastructure.topology.subtitle")}
          badge={
            <span className={cn(referenceSelectClass, referenceSelectUnavailableClass)}>
              <Select disabled aria-label={t("infrastructure.topology.environment")} title={unavailable}>
                <option>{t("shell.environment.production")}</option>
              </Select>
              <ChevronDown size={14} aria-hidden="true" />
            </span>
          }
        >
          <div className={topologyFlowClass}>
            <div className={topologyNodeClass}>
              <strong data-unavailable="">{t("infrastructure.topology.identitiesValue")}</strong>
              <small>{t("infrastructure.topology.identitiesDetail")}</small>
            </div>
            <span className={topologyLinkClass} aria-hidden="true" />
            <div className={cn(topologyNodeClass, topologyNodeBastionClass)}>
              <strong>{t("infrastructure.topology.bastion")}</strong>
              <small>{t("infrastructure.topology.bastionDetail")}</small>
            </div>
            <span className={topologyBranchClass} aria-hidden="true" />
            <div className={topologyTargetsClass}>
              {targets.map((target) => (
                <div className={cn(topologyNodeClass, topologyNodeTargetClass)} key={target}>
                  <strong>{t(`infrastructure.topology.${target}`)}</strong>
                  <small data-unavailable="">{t("infrastructure.topology.resourcesValue")}</small>
                </div>
              ))}
            </div>
          </div>
          <p className={referenceInlineNoteClass}>{t("infrastructure.topology.note")}</p>
        </ReferenceCard>

        <ReferenceCard
          title={t("infrastructure.health.title")}
          badge={<ReferenceState tone="quiet">{t("infrastructure.health.status")}</ReferenceState>}
        >
          <div className={clusterHealthClass}>
            {(["cpu", "memory", "storage"] as const).map((metric) => (
              <div className={clusterHealthRowClass} key={metric}>
                <div className={clusterHealthHeadClass}>
                  <span>{t(`infrastructure.health.${metric}`)}</span>
                  <strong data-unavailable="">{t("infrastructure.health.unavailableValue")}</strong>
                </div>
                <span className={clusterHealthTrackClass} aria-hidden="true" />
              </div>
            ))}
          </div>
          <ReferenceFacts className={clusterHealthLatencyClass}>
            <ReferenceFact label={t("infrastructure.health.latency")} value={t("infrastructure.health.unavailableValue")} unavailable />
          </ReferenceFacts>
          <p className={referenceInlineNoteClass}>{t("infrastructure.health.note")}</p>
        </ReferenceCard>
      </div>

      <ReferenceCard
        title={t("infrastructure.connectors.title")}
        className={cn(infrastructureConnectorsClass, referenceCardInsetHeadAndFootClass)}
        badge={
          onNavigate ? (
            <Button variant="ghost" className={referenceLinkButtonClass} onClick={() => onNavigate("accounts")}>
              {t("infrastructure.connectors.action")} <span aria-hidden="true">→</span>
            </Button>
          ) : undefined
        }
        footer={t("infrastructure.connectors.note")}
      >
        <div className={referenceTableWrapClass}>
          <table className={cn(referenceTableClass, referenceTableNarrowClass, infrastructureTableClass)}>
            <thead>
              <tr>
                <th scope="col">{t("infrastructure.connectors.columns.connector")}</th>
                <th scope="col">{t("infrastructure.connectors.columns.type")}</th>
                <th scope="col">{t("infrastructure.connectors.columns.resources")}</th>
                <th scope="col">{t("infrastructure.connectors.columns.sync")}</th>
                <th scope="col">{t("infrastructure.connectors.columns.state")}</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td colSpan={5} data-slot="table-empty" className={infrastructureTableEmptyClass}>
                  <strong>{t("infrastructure.connectors.unavailableTitle")}</strong>
                  <span>{t("infrastructure.connectors.unavailable")}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </ReferenceCard>
      </TabsContent>
      </Tabs>
    </AdminPage>
  );
}
