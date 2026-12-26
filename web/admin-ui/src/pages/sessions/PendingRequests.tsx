import { useMemo, useState } from "react";
import { Page, Session, isSessionParty } from "../../shared/api";
import { OnBehalfNote } from "./OnBehalf";
import { requestKindClass } from "./request-classes";
import { StatusBadge } from "../../shared/ui/StatusBadge";
import { referenceSearchClass, referenceTableRangeClass, referenceTableToolbarClass } from "../../shared/ui/reference-classes";
import { useAppTranslation } from "../../shared/i18n";
import { Alert, Badge, Button, Input, Label, dataTableClass, emptyStateClass, panelClass, sectionHeadingClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";

// The requests waiting for this user's decision — break-glass (ADR-0012) and approval (ADR-0067).
// Search is deliberately local to the bounded page returned by the Broker; the table never
// claims to search requests the caller cannot decide or records outside that page.
export function PendingRequests({
  pending,
  loading = false,
  onApprove,
  onReject,
  currentUserId,
}: {
  pending?: Page<Session>;
  loading?: boolean;
  currentUserId?: string;
  onApprove: (s: Session) => void;
  onReject: (s: Session) => void;
}) {
  const { t, i18n } = useAppTranslation();
  const [query, setQuery] = useState("");
  const visibleItems = useMemo(() => {
    const needle = query.trim().toLocaleLowerCase(i18n.language);
    if (!needle) return pending?.items ?? [];
    return (pending?.items ?? []).filter((session) =>
      [session.id, session.requestedBy, session.privilegedAccountId, session.justification, session.ticket ?? ""]
        .some((value) => value.toLocaleLowerCase(i18n.language).includes(needle)),
    );
  }, [i18n.language, pending, query]);
  const dateTime = (value?: string) => value
    ? new Intl.DateTimeFormat(i18n.language, { dateStyle: "short", timeStyle: "short" }).format(new Date(value))
    : "—";

  return (
    <section className={`${surfaceClass} ${panelClass} pending-requests`} aria-labelledby="pending-requests-title">
      <div data-slot="section-heading" className={sectionHeadingClass}>
        <h3 id="pending-requests-title">{t("sessions.pending.title")}</h3>
      </div>
      {loading ? <p data-slot="empty-state" className={emptyStateClass} role="status">{t("sessions.pending.loading")}</p> : null}
      {!loading && pending && pending.items.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("sessions.pending.empty")}</p> : null}
      {!loading && pending && pending.items.length > 0 ? (
        <>
          <div className={referenceTableToolbarClass}>
            <Label className={referenceSearchClass}>
              <Input
                type="search"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                aria-label={t("sessions.pending.searchAria")}
                placeholder={t("sessions.pending.searchPlaceholder")}
              />
            </Label>
            <p className={referenceTableRangeClass} aria-live="polite">
              {t("sessions.pending.scope", { shown: visibleItems.length, total: pending.items.length })}
            </p>
          </div>
          {visibleItems.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("sessions.pending.noMatch")}</p> : null}
          {visibleItems.length > 0 ? (
            <div className={tableWrapClass}>
              <table data-slot="data-table" className={dataTableClass}>
                <caption className={visuallyHiddenClass}>{t("sessions.pending.caption")}</caption>
                <thead>
                  <tr>
                    <th scope="col">{t("sessions.columns.session")}</th>
                    <th scope="col">{t("sessions.columns.type")}</th>
                    <th scope="col">{t("sessions.columns.requester")}</th>
                    <th scope="col">{t("sessions.columns.account")}</th>
                    <th scope="col">{t("sessions.columns.started")}</th>
                    <th scope="col">{t("sessions.columns.justification")}</th>
                    <th scope="col">{t("sessions.columns.ticket")}</th>
                    <th scope="col">{t("sessions.columns.expires")}</th>
                    <th scope="col">{t("sessions.columns.actions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {visibleItems.map((session) => {
                    const ownRequest = isSessionParty(session, currentUserId);
                    return (
                      <tr key={session.id}>
                        <td><code>{session.id}</code></td>
                        <td>
                          <div className={requestKindClass}>
                            <StatusBadge status={session.status} />
                            {session.breakGlass
                              ? <Badge tone="warning">{t("sessions.pending.emergency")}</Badge>
                              : <Badge>{t("sessions.pending.approval")}</Badge>}
                          </div>
                        </td>
                        <td>{session.requestedBy}<OnBehalfNote session={session} /></td>
                        <td>{session.privilegedAccountId}</td>
                        <td>{dateTime(session.createdAt)}</td>
                        <td>{session.justification}</td>
                        <td>{session.ticket ? <code>{session.ticket}</code> : "—"}</td>
                        <td>{dateTime(session.expiresAt)}</td>
                        <td data-slot="table-actions">
                          {ownRequest ? <Alert tone="warning">{t(session.requestedBy === currentUserId ? "sessions.pending.ownRequest" : "sessions.pending.partyRequest")}</Alert> : (
                            <div>
                              <Button aria-label={t("sessions.pending.approveAria", { id: session.id })} onClick={() => onApprove(session)}>
                                {t("sessions.pending.approve")}
                              </Button>
                              <Button variant="danger" aria-label={t("sessions.pending.rejectAria", { id: session.id })} onClick={() => onReject(session)}>
                                {t("sessions.pending.reject")}
                              </Button>
                            </div>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          ) : null}
        </>
      ) : null}
      {!loading && pending?.truncated ? <Alert tone="warning">{t("sessions.pending.truncated")}</Alert> : null}
    </section>
  );
}
