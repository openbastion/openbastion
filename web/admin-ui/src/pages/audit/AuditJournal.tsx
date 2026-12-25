import { FormEvent, useEffect, useRef, useState } from "react";
import { useCapabilities } from "../../shared/capabilities";
import { ApiError, AuditEvent, AuditEventPage } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { ReferencePager } from "../../shared/ui/ReferencePager";
import { Alert, Badge, Button, Form, Input, Label, Sheet, SheetContent, SheetDescription, SheetTitle, cn, dataTableClass, emptyStateClass, hintClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { toolbarDateClass } from "../sessions/sessions-classes";
import { referenceMockTableBadgesClass, referenceMockTableClass, referencePanelClass, referenceTableClass, referenceTableToolbarClass, referenceTableWrapClass, referenceUnavailableClass } from "../../shared/ui/reference-classes";

// The audit journal (ADR-0212): pages of the verified audit history. The server writes each read
// to the chain under the caller's name, so the tab asks for one page when it opens and nothing
// more until the reader acts. Each read adds an event: the next pages are asked for the closed
// window the first answer gave, or the pages would shift under the reader.

const dayMs = 24 * 60 * 60 * 1000;
export const maxJournalDays = 31;
const defaultDays = 7;
const pageSize = 20;

interface Filters { from: string; to: string; actor: string; action: string }
interface Window { dateFrom?: string; dateTo?: string }

const day = (ms: number) => new Date(ms).toISOString().slice(0, 10);
const isTime = (v: unknown) => typeof v === "string" && !Number.isNaN(Date.parse(v));
const isCount = (v: unknown) => Number.isSafeInteger(v) && Number(v) >= 0;

export function validEvent(value: unknown): value is AuditEvent {
  if (!value || typeof value !== "object") return false;
  const e = value as Record<string, unknown>;
  return typeof e.id === "string" && e.id !== "" && isTime(e.timestamp) &&
    [e.actor, e.action, e.resourceType, e.resourceId, e.emitter].every((v) => typeof v === "string") &&
    [e.terminationReason, e.terminationBatchId, e.requestedBy, e.onBehalfOf].every((v) => v === undefined || typeof v === "string") &&
    typeof e.resourceWithheld === "boolean" && (e.result === "success" || e.result === "failure");
}

export function validPage(value: unknown, page: number): value is AuditEventPage {
  if (!value || typeof value !== "object") return false;
  const v = value as Record<string, unknown>;
  return v.page === page && v.pageSize === pageSize && isCount(v.totalItems) &&
    isTime(v.dateFrom) && isTime(v.dateTo) && isTime(v.asOf) &&
    Array.isArray(v.items) && v.items.length <= pageSize && v.items.length <= Number(v.totalItems) && v.items.every(validEvent);
}

// windowOf turns two UTC days, both included, into the window to ask for. When the last day is
// today, dateTo is left out: the server ends the window at its own clock, not at this browser's.
export function windowOf(fromDay: string, toDay: string, now: number): Window | "invalid" | "tooLong" {
  const from = Date.parse(`${fromDay}T00:00:00Z`);
  const end = Date.parse(`${toDay}T00:00:00Z`) + dayMs;
  if (Number.isNaN(from) || Number.isNaN(end) || from >= end || from > now) return "invalid";
  if (end - from > maxJournalDays * dayMs) return "tooLong";
  const iso = (ms: number) => new Date(ms).toISOString().replace(".000Z", "Z");
  return end > now ? { dateFrom: iso(from) } : { dateFrom: iso(from), dateTo: iso(end) };
}

const timeOf = (value: string) => new Date(value).toISOString().replace("T", " ").replace(/\.\d+Z$/, "").replace("Z", "");

function errorText(error: unknown, t: (key: string, values: Record<string, unknown>) => string): string {
  if (error instanceof ApiError) {
    switch (error.status) {
      case 400: return t("auditJournal.errors.query", {});
      case 403: return t("auditJournal.errors.forbidden", {});
      case 404: return t("auditJournal.errors.notFound", {});
      case 429: return error.retryAfter ? t("auditJournal.errors.busyFor", { seconds: error.retryAfter }) : t("auditJournal.errors.busy", {});
      case 503: return t("auditJournal.errors.unavailable", {});
    }
  }
  return t("auditJournal.errors.generic", {});
}

export function AuditJournal({ now = () => Date.now() }: { now?: () => number } = {}) {
  const { api } = useSignedIn();
  const { t } = useAppTranslation();
  const { status, visible } = useCapabilities();
  const [form, setForm] = useState<Filters>(() => ({ from: day(now() - (defaultDays - 1) * dayMs), to: day(now()), actor: "", action: "" }));
  // applied: the filters of the page shown, which paging keeps while the form is being edited.
  const [applied, setApplied] = useState<Filters>(form);
  const [result, setResult] = useState<AuditEventPage>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const [selected, setSelected] = useState<string>();
  const latest = useRef(0);
  const allowed = status !== "loading" && visible("audit.journal");

  const read = async (filters: Filters, page: number, window: Window) => {
    const request = ++latest.current;
    setLoading(true);
    setError(undefined);
    setResult(undefined);
    try {
      const query = new URLSearchParams({ page: String(page), pageSize: String(pageSize), ...window });
      if (filters.actor) query.set("actor", filters.actor);
      if (filters.action) query.set("action", filters.action);
      const response = await api.request<unknown>("GET", `/audit/events?${query.toString()}`);
      if (request !== latest.current) return;
      if (!validPage(response, page)) throw new Error("not a page of the audit journal");
      setResult(response);
    } catch (err) {
      if (request === latest.current) setError(errorText(err, t));
    } finally {
      if (request === latest.current) setLoading(false);
    }
  };

  const search = (filters: Filters) => {
    const window = windowOf(filters.from, filters.to, now());
    if (window === "invalid" || window === "tooLong") {
      latest.current += 1;
      setLoading(false);
      setResult(undefined);
      setError(window === "tooLong" ? t("auditJournal.errors.tooLong", { days: maxJournalDays }) : t("auditJournal.errors.period"));
      return;
    }
    setApplied(filters);
    void read(filters, 1, window);
  };

  useEffect(() => {
    if (allowed) search(form);
    return () => { latest.current += 1; };
    // One read when the tab opens for those whose policies allow it; the form decides the others.
  }, [allowed, api]);

  if (status === "loading") return <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("common.loading")}</p>;
  // ADR-0131: for those whose policies open the journal; for the others, the tab says why.
  if (!allowed) {
    return (
      <section className={cn(surfaceClass, referencePanelClass, referenceUnavailableClass)} aria-label={t("auditJournal.title")}>
        <h3>{t("auditJournal.title")}</h3>
        <p>{t("auditJournal.notGranted")}</p>
      </section>
    );
  }

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const filters = { ...form, actor: form.actor.trim(), action: form.action.trim() };
    setForm(filters);
    search(filters);
  };
  const field = (name: keyof Filters) => ({
    value: form[name],
    onChange: (event: { target: { value: string } }) => { const { value } = event.target; setForm((f) => ({ ...f, [name]: value })); },
  });

  return (
    <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("auditJournal.title")}>
      <Form className={referenceTableToolbarClass} onSubmit={submit} aria-label={t("auditJournal.filters.aria")}>
        <Label className={toolbarDateClass}><span>{t("auditJournal.filters.from")}</span><Input type="date" required max={day(now())} {...field("from")} /></Label>
        <Label className={toolbarDateClass}><span>{t("auditJournal.filters.to")}</span><Input type="date" required max={day(now())} {...field("to")} /></Label>
        <Label className={toolbarDateClass}><span>{t("auditJournal.filters.action")}</span><Input maxLength={64} pattern="\s*[a-z0-9_.]*\s*" title={t("auditJournal.filters.actionHint")} placeholder="session.create" {...field("action")} /></Label>
        <Label className={toolbarDateClass}><span>{t("auditJournal.filters.actor")}</span><Input maxLength={256} title={t("auditJournal.filters.actorHint")} placeholder={t("auditJournal.filters.actorPlaceholder")} {...field("actor")} /></Label>
        <Button type="submit" variant="primary" disabled={loading}>{t("auditJournal.filters.submit")}</Button>
      </Form>
      {loading ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("auditJournal.loading")}</p> : null}
      {error ? <Alert tone="danger">{error}</Alert> : null}
      {result && result.items.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("auditJournal.empty")}</p> : null}
      {result && result.items.length > 0 ? (
        <div className={cn(tableWrapClass, referenceTableWrapClass)}>
          <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass, referenceMockTableClass, referenceMockTableBadgesClass)}>
            <caption className={visuallyHiddenClass}>{t("auditJournal.title")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("auditJournal.columns.timestamp")}</th>
                <th scope="col">{t("auditJournal.columns.actor")}</th>
                <th scope="col">{t("auditJournal.columns.action")}</th>
                <th scope="col">{t("auditJournal.columns.resource")}</th>
                <th scope="col">{t("auditJournal.columns.result")}</th>
                <th scope="col"><span className={visuallyHiddenClass}>{t("auditJournal.columns.details")}</span></th>
              </tr>
            </thead>
            <tbody>
              {result.items.map((event) => (
                <tr key={event.id}>
                  <td><time dateTime={event.timestamp}>{timeOf(event.timestamp)}</time></td>
                  <td>{event.actor || t("auditJournal.system")}</td>
                  <td><code>{event.action}</code></td>
                  <td><Resource event={event} /></td>
                  <td><Result event={event} /></td>
                  <td><Button variant="ghost" aria-label={t("auditJournal.detail.open", { id: event.id })} onClick={() => setSelected(event.id)}>{t("auditJournal.columns.details")}</Button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {result && result.totalItems > 0 ? (
        <ReferencePager page={result.page} pageSize={result.pageSize} totalItems={result.totalItems} noun={t("auditJournal.noun")}
          onPage={(page) => void read(applied, page, { dateFrom: result.dateFrom, dateTo: result.dateTo })} />
      ) : null}
      <p data-slot="hint" className={cn(hintClass, "[padding:0_var(--ob-reference-card-padding-x)_1rem]")}>{t("auditJournal.recorded", { days: maxJournalDays })}</p>
      <AuditEventDetail eventId={selected} onClose={() => setSelected(undefined)} />
    </section>
  );
}

function Resource({ event }: { event: AuditEvent }) {
  const { t } = useAppTranslation();
  return <>{event.resourceType} {event.resourceWithheld ? <em title={t("auditJournal.withheldWhy")}>{t("auditJournal.withheld")}</em> : event.resourceId}</>;
}

function Result({ event }: { event: AuditEvent }) {
  const { t } = useAppTranslation();
  return <Badge tone={event.result === "success" ? "success" : "danger"}>{t(`auditJournal.results.${event.result}`)}</Badge>;
}

// One event with its signature, read again from the verified history: a second audited read, made
// only when the reader opens it.
function AuditEventDetail({ eventId, onClose }: { eventId?: string; onClose: () => void }) {
  const { api } = useSignedIn();
  const { t } = useAppTranslation();
  const [event, setEvent] = useState<AuditEvent>();
  const [error, setError] = useState<string>();

  useEffect(() => {
    setEvent(undefined);
    setError(undefined);
    if (!eventId) return;
    let current = true;
    api.request<unknown>("GET", `/audit/events/${encodeURIComponent(eventId)}`)
      .then((response) => {
        if (!current) return;
        if (!validEvent(response) || response.id !== eventId || !response.signature) throw new Error("not the audit event asked for");
        setEvent(response);
      })
      .catch((err: unknown) => { if (current) setError(errorText(err, t)); });
    return () => { current = false; };
  }, [api, eventId]);

  return (
    <Sheet open={Boolean(eventId)} onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent side="right" className="h-full max-h-none w-[min(36rem,calc(100vw-1.5rem))] rounded-none max-sm:w-full">
        <SheetTitle>{t("auditJournal.detail.title")}</SheetTitle>
        <SheetDescription>{t("auditJournal.detail.description")}</SheetDescription>
        {eventId && !event && !error ? <p role="status">{t("auditJournal.loading")}</p> : null}
        {error ? <Alert tone="danger">{error}</Alert> : null}
        {event ? (
          <dl className="grid grid-cols-[minmax(8rem,0.7fr)_minmax(0,1.3fr)] gap-x-4 gap-y-3 text-sm [&_dd]:[overflow-wrap:anywhere]">
            <dt>{t("auditJournal.detail.id")}</dt><dd><code>{event.id}</code></dd>
            <dt>{t("auditJournal.columns.timestamp")}</dt><dd><time dateTime={event.timestamp}>{event.timestamp}</time></dd>
            <dt>{t("auditJournal.columns.actor")}</dt><dd>{event.actor || t("auditJournal.system")}</dd>
            <dt>{t("auditJournal.columns.action")}</dt><dd><code>{event.action}</code></dd>
            <dt>{t("auditJournal.columns.resource")}</dt><dd><Resource event={event} />{event.resourceWithheld ? <p data-slot="hint" className={hintClass}>{t("auditJournal.withheldWhy")}</p> : null}</dd>
            <dt>{t("auditJournal.columns.result")}</dt><dd><Result event={event} /></dd>
            {event.requestedBy ? <><dt>{t("auditJournal.detail.requestedBy")}</dt><dd><code>{event.requestedBy}</code></dd></> : null}
            {event.onBehalfOf ? <><dt>{t("auditJournal.detail.onBehalfOf")}</dt><dd><code>{event.onBehalfOf}</code></dd></> : null}
            {event.terminationReason ? <><dt>{t("auditJournal.detail.terminationReason")}</dt><dd>{event.terminationReason}</dd></> : null}
            {event.terminationBatchId ? <><dt>{t("auditJournal.detail.terminationBatch")}</dt><dd><code>{event.terminationBatchId}</code></dd></> : null}
            <dt>{t("auditJournal.detail.emitter")}</dt><dd>{event.emitter || "—"}</dd>
            <dt>{t("auditJournal.detail.signature")}</dt><dd><code>{event.signature}</code><p data-slot="hint" className={hintClass}>{t("auditJournal.detail.signatureNote")}</p></dd>
          </dl>
        ) : null}
        <Button onClick={onClose}>{t("auditJournal.detail.close")}</Button>
      </SheetContent>
    </Sheet>
  );
}
