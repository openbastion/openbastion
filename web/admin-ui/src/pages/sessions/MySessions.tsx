import { useCallback, useEffect, useState } from "react";
import { Alert, Badge, Button, Label, Select, dataTableClass, cn, emptyStateClass, pagerClass, sectionHeadingClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { ApiError, Session, SessionSearchResult } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { referenceCellNoteClass, referencePanelClass, referenceSelectClass, referenceTableToolbarClass } from "../../shared/ui/reference-classes";

// The sessions the caller requested (GET /me/sessions, ADR-0161): granted or refused, newest
// first, each with its status at the time of the read. The server returns the caller's own and
// nothing else; a page it cannot vouch for is a 503, and this page then shows no list rather than
// part of one.

const statuses = ["pending_approval", "active", "expired", "terminated", "denied"] as const;
const pageSize = 50;

function validPage(v: unknown): v is SessionSearchResult {
  if (!v || typeof v !== "object") return false;
  const p = v as Record<string, unknown>;
  return typeof p.next === "string" && Array.isArray(p.sessions) && p.sessions.every((s) => {
    const x = s as Record<string, unknown>;
    return !!x && typeof x.id === "string" && typeof x.status === "string" && typeof x.privilegedAccountId === "string";
  });
}

export function MySessions({ onOpen }: { onOpen: (sessionId: string) => void }) {
  const { api } = useSignedIn();
  const { t } = useAppTranslation();
  const [status, setStatus] = useState("");
  const [sessions, setSessions] = useState<Session[]>([]);
  const [next, setNext] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>();

  const load = useCallback(async (before: string, filter: string) => {
    setLoading(true);
    setError(undefined);
    try {
      const q = new URLSearchParams({ limit: String(pageSize) });
      if (filter) q.set("status", filter);
      if (before) q.set("before", before);
      const page = await api.request<unknown>("GET", `/me/sessions?${q.toString()}`);
      if (!validPage(page)) throw new Error("not a page of sessions");
      setSessions((current) => (before ? [...current, ...page.sessions] : page.sessions));
      setNext(page.next);
    } catch (err) {
      setSessions([]);
      setNext("");
      setError(err instanceof ApiError && err.status === 503 ? t("sessions.mine.errors.unavailable") : t("sessions.mine.errors.generic"));
    } finally {
      setLoading(false);
    }
  }, [api, t]);

  useEffect(() => { void load("", status); }, [load, status]);

  return (
    <section className={cn(surfaceClass, referencePanelClass, "my-sessions")} aria-labelledby="my-sessions-title">
      <div data-slot="section-heading" className={sectionHeadingClass}>
        <div>
          <h3 id="my-sessions-title">{t("sessions.mine.title")}</h3>
          <p>{t("sessions.mine.description")}</p>
        </div>
      </div>
      <div className={referenceTableToolbarClass}>
        <Label className={referenceSelectClass}>
          <Select aria-label={t("sessions.mine.status")} value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="">{t("sessions.mine.allStatuses")}</option>
            {statuses.map((s) => <option key={s} value={s}>{t(`common.status.${s}`)}</option>)}
          </Select>
        </Label>
      </div>
      {loading && sessions.length === 0 ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("sessions.mine.loading")}</p> : null}
      {error ? <Alert tone="danger"><p>{error}</p><Button onClick={() => void load("", status)}>{t("common.actions.retry")}</Button></Alert> : null}
      {!loading && !error && sessions.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{status ? t("sessions.mine.emptyFiltered") : t("sessions.mine.empty")}</p> : null}
      {sessions.length > 0 ? (
        <div className={tableWrapClass}>
          <table data-slot="data-table" className={dataTableClass}>
            <caption className={visuallyHiddenClass}>{t("sessions.mine.title")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("sessions.mine.columns.session")}</th>
                <th scope="col">{t("sessions.mine.columns.account")}</th>
                <th scope="col">{t("sessions.mine.columns.protocol")}</th>
                <th scope="col">{t("sessions.mine.columns.status")}</th>
                <th scope="col">{t("sessions.mine.columns.expires")}</th>
                <th scope="col"><span className={visuallyHiddenClass}>{t("sessions.mine.open")}</span></th>
              </tr>
            </thead>
            <tbody>
              {sessions.map((s) => (
                <tr key={s.id}>
                  <th scope="row"><code>{s.id}</code>{s.onBehalfOf ? <span className={referenceCellNoteClass}><Badge tone="info">{t("sessions.onBehalf.badge")}</Badge> {t("sessions.onBehalf.by", { who: s.requestedBy })}</span> : null}</th>
                  <td><code>{s.privilegedAccountId}</code></td>
                  <td>{s.protocol.toUpperCase()}</td>
                  <td>{t(`common.status.${s.status}`, { defaultValue: s.status })}</td>
                  <td>{s.expiresAt ? <time dateTime={s.expiresAt}>{new Date(s.expiresAt).toLocaleString()}</time> : "—"}</td>
                  <td><Button variant="ghost" onClick={() => onOpen(s.id)}>{t("sessions.mine.open")}</Button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {next && !error ? <div data-slot="pager" className={pagerClass}><Button disabled={loading} onClick={() => void load(next, status)}>{t("sessions.mine.more")}</Button></div> : null}
    </section>
  );
}
