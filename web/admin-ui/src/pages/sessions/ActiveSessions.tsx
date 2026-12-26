import { FormEvent, useCallback, useEffect, useState } from "react";
import { Account, Session, SessionSearchResult, Page, isSessionParty } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { OnBehalfNote } from "./OnBehalf";
import { BulkTerminationDialog, BulkTerminationResults, TerminationResult } from "./BulkTermination";
import { GatedButton } from "../../shared/ui/GatedButton";
import { useCapabilities } from "../../shared/capabilities";
import { useAppTranslation } from "../../shared/i18n";
import { Notice } from "../../shared/Notice";
import { StatusBadge } from "../../shared/ui/StatusBadge";
import { Badge, Button, Checkbox, Form, Input, Label, Select, cn, emptyStateClass, surfaceClass, visuallyHiddenClass } from "@openbastion/ui";
import { toolbarDateClass } from "./sessions-classes";
import { useDirectoryDisplayNames } from "./useDirectoryDisplayNames";
import { referenceAddressClass, referenceCellNoteClass, referenceIdentifierClass, referencePagerClass, referencePanelClass, referencePanelHeadingClass, referencePillClass, referenceSearchClass, referenceSelectClass, referenceTableClass, referenceTableFooterClass, referenceTableRangeClass, referenceTableToolbarClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";

const MAX_WINDOW_MS = 31 * 24 * 60 * 60 * 1000;

function localDateTime(value: Date): string {
  const local = new Date(value.getTime() - value.getTimezoneOffset() * 60_000);
  return local.toISOString().slice(0, 16);
}

function defaultRange(): { from: string; to: string } {
  const to = new Date();
  return { from: localDateTime(new Date(to.getTime() - 24 * 60 * 60 * 1000)), to: localDateTime(to) };
}

function iso(value: string): string {
  return new Date(value).toISOString();
}

function validRange(from: string, to: string): boolean {
  const start = Date.parse(from);
  const end = Date.parse(to);
  return Number.isFinite(start) && Number.isFinite(end) && end > start && end - start <= MAX_WINDOW_MS;
}

function formatDate(value: string, locale: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString(locale, { dateStyle: "short", timeStyle: "short" });
}

interface Criteria {
  from: string;
  to: string;
  query: string;
  protocol: string;
}

// ADR-0198: the Broker's audited search is the only source of active sessions. No separate
// unscoped feed is introduced; a failed/partial read never leaves stale rows on screen.
export function ActiveSessions({ onInspect }: { onInspect?: (sessionId: string, trigger: HTMLButtonElement) => void } = {}) {
  const { t, i18n } = useAppTranslation();
  const { api, who } = useSignedIn();
  const { can } = useCapabilities();
  const [initial] = useState(() => defaultRange());
  const [from, setFrom] = useState(initial.from);
  const [to, setTo] = useState(initial.to);
  const [query, setQuery] = useState("");
  const [protocol, setProtocol] = useState("");
  const [criteria, setCriteria] = useState<Criteria>({ ...initial, query: "", protocol: "" });
  const [page, setPage] = useState<SessionSearchResult>();
  const [cursorStack, setCursorStack] = useState<string[]>([]);
  const [pageNumber, setPageNumber] = useState(1);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>();
  const [lastRead, setLastRead] = useState<string>();
  const [accountNames, setAccountNames] = useState<Record<string, string>>({});
  const [directoryRefreshKey, setDirectoryRefreshKey] = useState(0);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [confirming, setConfirming] = useState<Session[]>();
  const [results, setResults] = useState<TerminationResult[]>();
  const requesterName = useDirectoryDisplayNames(page?.sessions.flatMap((session) => [session.requestedBy, session.onBehalfOf ?? ""]) ?? [], directoryRefreshKey);

  useEffect(() => {
    if (!page?.sessions.length || !can("accounts.list")) return;
    let current = true;
    api.request<Page<Account>>("GET", "/vault/accounts?page=1&pageSize=100")
      .then((result) => {
        if (!current) return;
        setAccountNames(Object.fromEntries(result.items.map((account) => [account.id, account.name])));
      })
      .catch(() => { if (current) setAccountNames({}); });
    return () => { current = false; };
  }, [api, can, page?.sessions.length]);

  // The selection is of what is on screen: it never survives another search or another page. `keep`
  // is for the one reading that follows a grouped termination (ADR-0224 §9).
  const load = useCallback(async (filters: Criteria, cursor = "", keep: string[] = []) => {
    setLoading(true);
    setError(undefined);
    setPage(undefined);
    try {
      const params = new URLSearchParams({ status: "active", from: iso(filters.from), to: iso(filters.to) });
      if (filters.query.trim()) params.set("q", filters.query.trim());
      if (filters.protocol) params.set("protocol", filters.protocol);
      if (cursor) params.set("cursor", cursor);
      const result = await api.request<SessionSearchResult>("GET", `/sessions/search?${params.toString()}`);
      setPage(result);
      setSelected(new Set(keep));
      setDirectoryRefreshKey((value) => value + 1);
      setLastRead(new Date().toISOString());
    } catch (err) {
      // A 503 means the audit or authorization prerequisite did not complete. Do not retain or
      // show a stale/partial page as if it were current.
      setPage(undefined);
      setError(err);
    } finally {
      setLoading(false);
    }
  }, [api]);

  useEffect(() => { void load(criteria); }, [load, criteria]);

  const accountName = (id: string) => accountNames[id] ?? id;
  // Who may end a session: its requester, the person it is for (ADR-0207), or a policy on its account, which the server alone knows
  // account by account (ADR-0017). An account not covered is answered `forbidden`.
  const mayEnd = (session: Session) => can("sessions.terminate") || isSessionParty(session, who?.sub);
  const selectable = page?.sessions.filter(mayEnd) ?? [];
  const chosen = selectable.filter((session) => selected.has(session.id));

  function toggle(id: string) {
    setSelected((current) => {
      const next = new Set(current);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }

  const readAgain = (keep: string[]) => load(criteria, cursorStack[cursorStack.length - 1] ?? "", keep);

  function search(event: FormEvent) {
    event.preventDefault();
    if (!validRange(from, to)) {
      setError(new Error(t("sessions.active.invalidRange")));
      return;
    }
    if (query.trim().length > 0 && query.trim().length < 3) {
      setError(new Error(t("sessions.active.queryTooShort")));
      return;
    }
    setCursorStack([]);
    setPageNumber(1);
    setCriteria({ from, to, query, protocol });
  }

  function nextPage() {
    if (!page?.next) return;
    setCursorStack((stack) => [...stack, page.next]);
    setPageNumber((value) => value + 1);
    void load(criteria, page.next);
  }

  function previousPage() {
    if (cursorStack.length === 0) return;
    const stack = cursorStack.slice(0, -1);
    setCursorStack(stack);
    setPageNumber((value) => Math.max(1, value - 1));
    void load(criteria, stack[stack.length - 1] ?? "");
  }

  function clearFilters() {
    setFrom(initial.from);
    setTo(initial.to);
    setQuery("");
    setProtocol("");
    setCursorStack([]);
    setPageNumber(1);
    setCriteria({ ...initial, query: "", protocol: "" });
  }

  const hasAdditionalFilters = Boolean(criteria.query.trim() || criteria.protocol || criteria.from !== initial.from || criteria.to !== initial.to);

  return (
    <section className={cn(surfaceClass, referencePanelClass)} aria-labelledby="active-sessions-title">
      <div className={referencePanelHeadingClass}>
        <div>
          <h3 id="active-sessions-title">{t("sessions.active.title")}</h3>
          <p>{t("sessions.active.description")}</p>
          {lastRead ? <p data-slot="hint">{t("sessions.active.lastRead", { date: formatDate(lastRead, i18n.language) })}</p> : null}
        </div>
        <div className="flex flex-wrap justify-end gap-[0.5rem]">
          <GatedButton capability="sessions.terminate" extraAllowed={selectable.length > 0} type="button" variant="danger" disabled={loading || chosen.length === 0} onClick={() => setConfirming(chosen)}>
            {t("sessions.bulk.open", { count: chosen.length })}
          </GatedButton>
          <Button type="button" variant="secondary" disabled={loading} onClick={() => { setCursorStack([]); setPageNumber(1); void load(criteria); }}>
            {t("sessions.active.refresh")}
          </Button>
        </div>
      </div>
      <Form className={referenceTableToolbarClass} onSubmit={search} aria-label={t("sessions.active.filtersAria")}>
        <Label className={referenceSearchClass}>
          <Input type="search" aria-label={t("sessions.active.query")} maxLength={256} value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t("sessions.active.queryPlaceholder")} />
        </Label>
        <Label className={referenceSelectClass}>
          <Select aria-label={t("sessions.active.protocol")} value={protocol} onChange={(event) => setProtocol(event.target.value)}>
            <option value="">{t("sessions.active.allProtocols")}</option>
            {(["ssh", "rdp", "vnc", "postgresql"] as const).map((value) => <option key={value} value={value}>{value === "postgresql" ? "PostgreSQL" : value.toUpperCase()}</option>)}
          </Select>
        </Label>
        <Label className={toolbarDateClass}>
          <span>{t("sessions.active.from")}</span>
          <Input type="datetime-local" value={from} onChange={(event) => setFrom(event.target.value)} required />
        </Label>
        <Label className={toolbarDateClass}>
          <span>{t("sessions.active.to")}</span>
          <Input type="datetime-local" value={to} onChange={(event) => setTo(event.target.value)} required />
        </Label>
        <Button type="submit" variant="primary" disabled={loading}>{t("sessions.active.search")}</Button>
      </Form>
      {results && !confirming ? <BulkTerminationResults results={results} accountName={accountName} onClose={() => setResults(undefined)} /> : null}
      <Notice error={error} />
      {loading ? <p data-slot="empty-state" className={emptyStateClass} role="status">{t("sessions.active.loading")}</p> : null}
      {!loading && page && page.sessions.length === 0 ? (
        <div data-slot="empty-state" className={emptyStateClass}>
          <p>{t(hasAdditionalFilters ? "sessions.active.emptyFiltered" : "sessions.active.empty")}</p>
          {hasAdditionalFilters ? <Button type="button" variant="secondary" onClick={clearFilters}>{t("sessions.active.clearFilters")}</Button> : null}
        </div>
      ) : null}
      {!loading && page && page.sessions.length > 0 ? (
        <div className={referenceTableWrapClass}>
          <table className={referenceTableClass}>
            <caption className={visuallyHiddenClass}>{t("sessions.active.caption")}</caption>
            <thead><tr>
              <th scope="col">
                <Checkbox aria-label={t("sessions.bulk.selectPage")} disabled={selectable.length === 0} checked={chosen.length > 0 && chosen.length === selectable.length}
                  ref={(box) => { if (box) box.indeterminate = chosen.length > 0 && chosen.length < selectable.length; }}
                  onChange={(event) => setSelected(new Set(event.target.checked ? selectable.map((session) => session.id) : []))} />
              </th>
              <th scope="col">{t("sessions.columns.requester")}</th>
              <th scope="col">{t("sessions.columns.account")}</th>
              <th scope="col">{t("sessions.columns.protocol")}</th>
              <th scope="col">{t("sessions.columns.status")}</th>
              <th scope="col">{t("sessions.columns.expires")}</th>
              <th scope="col">{t("sessions.active.breakGlass")}</th>
              <th scope="col">{t("sessions.columns.ticket")}</th>
              {/* relative: the hidden text is clipped with the table instead of widening the page. */}
              {onInspect ? <th scope="col" className="relative"><span className={visuallyHiddenClass}>{t("sessions.inspect.column")}</span></th> : null}
            </tr></thead>
            <tbody>{page.sessions.map((session: Session) => (
              <tr key={session.id}>
                <td><Checkbox aria-label={t("sessions.bulk.select", { id: session.id })} disabled={!mayEnd(session)} checked={selected.has(session.id)} onChange={() => toggle(session.id)} /></td>
                <td>
                  <span className={referenceIdentifierClass}>{requesterName(session.requestedBy)}</span>
                  <span className={referenceCellNoteClass}><code>{session.id}</code></span>
                  <OnBehalfNote session={session} person={requesterName} />
                </td>
                <td><span className={referenceAddressClass}>{accountName(session.privilegedAccountId)}</span></td>
                <td><Badge className={referencePillClass}>{session.protocol.toUpperCase()}</Badge></td>
                <td><StatusBadge status={session.status} /></td>
                <td><time dateTime={session.expiresAt}>{formatDate(session.expiresAt, i18n.language)}</time></td>
                <td>{session.breakGlass ? t("sessions.active.yes") : t("sessions.active.no")}</td>
                <td>{session.ticket ? <code>{session.ticket}</code> : "—"}</td>
                {/* Its own column (maquette 05): the requester's cell stays two lines, name and session. */}
                {onInspect ? <td className="text-right"><Button type="button" variant="secondary" aria-label={t("sessions.inspect.openFor", { id: session.id })} onClick={(event) => onInspect(session.id, event.currentTarget)}>{t("sessions.inspect.open")}</Button></td> : null}
              </tr>
            ))}</tbody>
          </table>
        </div>
      ) : null}
      {!loading && page ? (
        <div className={referenceTableFooterClass}>
          <p className={referenceTableRangeClass}>{t("sessions.active.resultsOnPage", { count: page.sessions.length })} · {t("sessions.history.page", { page: pageNumber })}</p>
          <nav className={referencePagerClass} aria-label={t("common.pager.aria")}>
            <Button variant="ghost" aria-label={t("sessions.history.previous")} disabled={cursorStack.length === 0} onClick={previousPage}>‹</Button>
            <Button variant="ghost" aria-current="page">{pageNumber}</Button>
            <Button variant="ghost" aria-label={t("sessions.history.next")} disabled={!page.next} onClick={nextPage}>›</Button>
          </nav>
        </div>
      ) : null}
      {confirming ? (
        <BulkTerminationDialog
          sessions={confirming}
          accountName={accountName}
          onDone={(done) => {
            setResults(done);
            void readAgain(done.filter((result) => result.outcome === "unavailable").map((result) => result.session.id));
          }}
          onClose={(uncertain) => {
            setConfirming(undefined);
            if (uncertain) void readAgain(confirming.map((session) => session.id));
          }}
        />
      ) : null}
    </section>
  );
}
