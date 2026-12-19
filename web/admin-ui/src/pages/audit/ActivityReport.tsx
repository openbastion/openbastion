import { useState } from "react";
import { useCapabilities } from "../../shared/capabilities";
import { ActivityDecisionCounts, ActivitySeverityCounts, ApiError, ServedPrivilegedActivityReport } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { Alert, Badge, Button, Input, Label, dataTableClass, cn, emptyStateClass, sectionHeadingClass, surfaceClass, tableWrapClass, visuallyHiddenClass, mutedTextClass } from "@openbastion/ui";
import { referencePanelClass, referenceUnavailableClass } from "../../shared/ui/reference-classes";

// The privileged-activity report (ADR-0160): what happened on privileged access over a closed
// period, counted by the Audit Service on the verified audit history. Each read is written to
// the chain under the caller's name before it is served. The page shows what the server counted
// and nothing it did not: an answer that does not have the shape of a report is not shown.

const dayMs = 24 * 60 * 60 * 1000;
export const maxReportDays = 92;
// The server's clock decides whether a period has ended: a period that ends now by this
// browser's clock could still be open by the server's. A few seconds of margin.
const clockMarginMs = 5000;

const count = (v: unknown) => Number.isSafeInteger(v) && Number(v) >= 0;
const isTime = (v: unknown) => typeof v === "string" && !Number.isNaN(Date.parse(v));
const severities = ["info", "low", "medium", "high", "critical", "unknown"] as const;
const counts = (v: unknown, keys: readonly string[]) =>
  !!v && typeof v === "object" && keys.every((k) => count((v as Record<string, unknown>)[k]));
const rows = (v: unknown, key: string, keys: readonly string[]) =>
  Array.isArray(v) && v.every((r) => !!r && typeof r === "object" && typeof (r as Record<string, unknown>)[key] === "string" && counts(r, keys));

export function validReport(value: unknown): value is ServedPrivilegedActivityReport {
  if (!value || typeof value !== "object") return false;
  const v = value as Record<string, unknown>;
  if (typeof v.report_digest !== "string" || !/^[0-9a-f]{64}$/.test(v.report_digest)) return false;
  if (!isTime(v.as_of) || typeof v.served_event_id !== "string" || !v.served_event_id) return false;
  if (!["retained_audit_chain", "verified_archives_and_retained_chain"].includes(String(v.coverage))) return false;
  if (!count(v.scanned_events) || !count(v.archived_events) || Number(v.archived_events) > Number(v.scanned_events)) return false;
  const r = v.report as Record<string, unknown> | undefined;
  if (!r || typeof r !== "object" || r.version !== 1 || !isTime(r.from) || !isTime(r.to) || !count(r.events_in_period)) return false;
  const alerts = r.alerts as Record<string, unknown> | undefined;
  return rows(r.by_action, "action", ["succeeded", "failed"]) &&
    rows(r.sessions, "protocol", ["created", "connected", "terminated", "expired"]) &&
    counts(r.approvals, ["requested", "approved", "rejected"]) &&
    counts(r.break_glass, ["requested", "approved", "rejected"]) &&
    counts(r.secret_injections, ["completed", "failed", "outcome_unknown"]) &&
    !!alerts && counts(alerts.detected, severities) && counts(alerts.acknowledged, severities);
}

// periodOf turns two days, both included, into the closed period the server is asked for:
// [from 00:00 UTC, the day after to 00:00 UTC), ended now when that is later than now.
export function periodOf(fromDay: string, toDay: string, now: number): { from: string; to: string } | "invalid" | "tooLong" {
  const from = Date.parse(`${fromDay}T00:00:00Z`);
  const endOfTo = Date.parse(`${toDay}T00:00:00Z`) + dayMs;
  if (Number.isNaN(from) || Number.isNaN(endOfTo)) return "invalid";
  const to = Math.min(endOfTo, Math.floor((now - clockMarginMs) / 1000) * 1000);
  if (from >= to) return "invalid";
  if (to - from > maxReportDays * dayMs) return "tooLong";
  return { from: new Date(from).toISOString().replace(".000Z", "Z"), to: new Date(to).toISOString().replace(".000Z", "Z") };
}

const day = (ms: number) => new Date(ms).toISOString().slice(0, 10);

function errorKey(error: unknown): string {
  if (error instanceof ApiError) {
    switch (error.status) {
      case 400: return "activityReport.errors.period";
      case 403: return "activityReport.errors.forbidden";
      case 422: return "activityReport.errors.tooLarge";
      case 429: return "activityReport.errors.busy";
      case 503: return "activityReport.errors.unavailable";
    }
  }
  return "activityReport.errors.generic";
}

export function ActivityReport({ now = () => Date.now() }: { now?: () => number } = {}) {
  const { api } = useSignedIn();
  const { t } = useAppTranslation();
  const { visible } = useCapabilities();
  const [fromDay, setFromDay] = useState(() => day(now() - 29 * dayMs));
  const [toDay, setToDay] = useState(() => day(now()));
  const [result, setResult] = useState<ServedPrivilegedActivityReport>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();

  // ADR-0131: for those whose policies open the report; for the others, the tab says why.
  if (!visible("audit.activityReport")) {
    return (
      <section className={cn(surfaceClass, referencePanelClass, referenceUnavailableClass)} aria-label={t("activityReport.title")}>
        <h3>{t("activityReport.title")}</h3>
        <p>{t("activityReport.notGranted")}</p>
      </section>
    );
  }

  const read = async () => {
    const period = periodOf(fromDay, toDay, now());
    if (period === "invalid" || period === "tooLong") {
      setResult(undefined);
      setError(period === "tooLong" ? t("activityReport.errors.tooLong", { days: maxReportDays }) : t("activityReport.errors.period"));
      return;
    }
    setLoading(true);
    setError(undefined);
    try {
      const query = new URLSearchParams(period);
      const response = await api.request<unknown>("GET", `/reports/privileged-activity?${query.toString()}`);
      if (!validReport(response)) throw new Error("not a privileged-activity report");
      setResult(response);
    } catch (err) {
      setResult(undefined);
      setError(t(errorKey(err)));
    } finally {
      setLoading(false);
    }
  };

  const r = result?.report;
  const decisions = (label: string, c: ActivityDecisionCounts) => (
    <tr key={label}><th scope="row">{label}</th><td>{c.requested}</td><td>{c.approved}</td><td>{c.rejected}</td></tr>
  );
  const severityRow = (label: string, c: ActivitySeverityCounts) => (
    <tr key={label}><th scope="row">{label}</th>{severities.map((s) => <td key={s}>{c[s]}</td>)}</tr>
  );

  return (
    <section className={cn(surfaceClass, referencePanelClass, "activity-report")} aria-labelledby="activity-report-title">
      <div data-slot="section-heading" className={sectionHeadingClass}>
        <h3 id="activity-report-title">{t("activityReport.title")}</h3>
        <Badge>{t("activityReport.readOnly")}</Badge>
      </div>
      <p>{t("activityReport.description")}</p>
      <form className="activity-report-form" onSubmit={(e) => { e.preventDefault(); void read(); }}>
        <Label>{t("activityReport.from")}
          <Input type="date" required value={fromDay} max={day(now())} onChange={(e) => setFromDay(e.target.value)} />
        </Label>
        <Label>{t("activityReport.to")}
          <Input type="date" required value={toDay} max={day(now())} onChange={(e) => setToDay(e.target.value)} />
        </Label>
        <Button type="submit" variant="primary" disabled={loading}>{t("activityReport.generate")}</Button>
      </form>
      <p className={mutedTextClass}>{t("activityReport.recorded", { days: maxReportDays })}</p>
      {loading ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("activityReport.loading")}</p> : null}
      {!loading && error ? <Alert tone="danger"><p>{error}</p></Alert> : null}
      {!loading && result && r ? (
        <div className="activity-report-result">
          <dl className="activity-report-coverage">
            <dt>{t("activityReport.period")}</dt>
            <dd><time dateTime={r.from}>{r.from}</time> → <time dateTime={r.to}>{r.to}</time> {t("activityReport.periodNote")}</dd>
            <dt>{t("activityReport.events")}</dt><dd>{r.events_in_period}</dd>
            <dt>{t("activityReport.coverage")}</dt>
            <dd>{t(`activityReport.coverageKinds.${result.coverage}`)} — {t("activityReport.scanned", { scanned: result.scanned_events, archived: result.archived_events })}</dd>
            <dt>{t("activityReport.asOf")}</dt><dd><time dateTime={result.as_of}>{result.as_of}</time></dd>
            <dt>{t("activityReport.digest")}</dt><dd><code className="activity-report-digest">{result.report_digest}</code></dd>
            {r.last_event_id ? <><dt>{t("activityReport.lastEvent")}</dt><dd><code>{r.last_event_id}</code></dd></> : null}
          </dl>
          <p className={mutedTextClass}>{t("activityReport.digestNote")}</p>
          {r.events_in_period === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("activityReport.empty")}</p> : null}

          <h4>{t("activityReport.sessions.title")}</h4>
          {r.sessions.length === 0 ? <p className={mutedTextClass}>{t("activityReport.none")}</p> : (
            <div className={tableWrapClass}><table data-slot="data-table" className={dataTableClass}>
              <thead><tr><th scope="col">{t("activityReport.sessions.protocol")}</th><th scope="col">{t("activityReport.sessions.created")}</th><th scope="col">{t("activityReport.sessions.connected")}</th><th scope="col">{t("activityReport.sessions.terminated")}</th><th scope="col">{t("activityReport.sessions.expired")}</th></tr></thead>
              <tbody>{r.sessions.map((s) => <tr key={s.protocol}><th scope="row">{s.protocol === "unknown" ? t("activityReport.sessions.unknown") : s.protocol}</th><td>{s.created}</td><td>{s.connected}</td><td>{s.terminated}</td><td>{s.expired}</td></tr>)}</tbody>
            </table></div>
          )}

          <h4>{t("activityReport.decisions.title")}</h4>
          <div className={tableWrapClass}><table data-slot="data-table" className={dataTableClass}>
            <thead><tr><th scope="col"><span className={visuallyHiddenClass}>{t("activityReport.decisions.kind")}</span></th><th scope="col">{t("activityReport.decisions.requested")}</th><th scope="col">{t("activityReport.decisions.approved")}</th><th scope="col">{t("activityReport.decisions.rejected")}</th></tr></thead>
            <tbody>{decisions(t("activityReport.decisions.approvals"), r.approvals)}{decisions(t("activityReport.decisions.breakGlass"), r.break_glass)}</tbody>
          </table></div>

          <h4>{t("activityReport.injections.title")}</h4>
          <p>{t("activityReport.injections.counts", { completed: r.secret_injections.completed, failed: r.secret_injections.failed, unknown: r.secret_injections.outcome_unknown })}</p>

          <h4>{t("activityReport.alerts.title")}</h4>
          <div className={tableWrapClass}><table data-slot="data-table" className={dataTableClass}>
            <thead><tr><th scope="col"><span className={visuallyHiddenClass}>{t("activityReport.alerts.kind")}</span></th>{severities.map((s) => <th scope="col" key={s}>{t(`activityReport.alerts.severity.${s}`)}</th>)}</tr></thead>
            <tbody>{severityRow(t("activityReport.alerts.detected"), r.alerts.detected)}{severityRow(t("activityReport.alerts.acknowledged"), r.alerts.acknowledged)}</tbody>
          </table></div>

          <h4>{t("activityReport.actions.title")}</h4>
          {r.by_action.length === 0 ? <p className={mutedTextClass}>{t("activityReport.none")}</p> : (
            <div className={tableWrapClass}><table data-slot="data-table" className={dataTableClass}>
              <thead><tr><th scope="col">{t("activityReport.actions.action")}</th><th scope="col">{t("activityReport.actions.succeeded")}</th><th scope="col">{t("activityReport.actions.failed")}</th></tr></thead>
              <tbody>{r.by_action.map((a) => <tr key={a.action}><th scope="row"><code>{a.action}</code></th><td>{a.succeeded}</td><td>{a.failed}</td></tr>)}</tbody>
            </table></div>
          )}
        </div>
      ) : null}
    </section>
  );
}
