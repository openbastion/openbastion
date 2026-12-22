import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router";
import { Alert, Badge, Button, mutedTextClass } from "@openbastion/ui";
import type { Api } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { remainingMinutes, statusTone } from "../sessions/sessions";
import { expiringSoon, loadAttention, type AttentionRead } from "./notifications";
import { portalCardClass, portalActionsClass, portalResourcesClass, portalSectionHeadClass } from "../../app/portal-classes";

// The portal's notifications (ADR-0137, ADR-0183): what the caller's own sessions say needs
// attention now — a request waiting for a decision, a session about to end, a session still open.
// Each line opens the object it names; nothing here acts on its own.

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

export function Notifications({ api, requester, accountNames, onSignOut }: {
  api: Api;
  requester: string;
  accountNames: ReadonlyMap<string, string>;
  onSignOut: () => void;
}) {
  const navigate = useNavigate();
  const [read, setRead] = useState<AttentionRead>({ phase: "loading" });

  useEffect(() => {
    const ctl = new AbortController();
    setRead({ phase: "loading" });
    loadAttention(api, requester, ctl.signal)
      .then((next) => { if (!ctl.signal.aborted) setRead(next); })
      .catch(() => { if (!ctl.signal.aborted) setRead({ phase: "unavailable" }); });
    return () => ctl.abort();
  }, [api, requester]);

  const now = Date.now();
  const expiring = useMemo(() => read.phase === "ready" ? expiringSoon(read.active, now) : [], [read, now]);
  const t = text.notifications;
  const name = (id: string) => accountNames.get(id) || id;
  const empty = read.phase === "ready" && read.pending.length === 0 && read.active.length === 0;

  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-notifications-title" aria-busy={read.phase === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-notifications-title">{t.title}</h1>
        <Button type="button" variant="secondary" onClick={() => navigate("/sessions")}>{text.nav.sessions}</Button>
      </div>
      <p className={mutedTextClass}>{t.intro}</p>
      {read.phase === "loading" ? <p role="status">{t.loading}</p> : null}
      {read.phase === "expired" ? <Alert tone="warning">{text.catalogue.expired} <Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert> : null}
      {read.phase === "unavailable" ? <Alert tone="danger">{t.unavailable}</Alert> : null}
      {empty ? <p role="status">{t.empty}</p> : null}
      {expiring.length > 0 ? (
        <Alert tone="warning">
          <h2>{t.expiringTitle}</h2>
          <ul>
            {expiring.map((s) => (
              <li key={s.id}>
                <button type="button" onClick={() => navigate(`/sessions/${encodeURIComponent(s.id)}`)}>{name(s.privilegedAccountId)}</button>{" "}
                <span className={mutedTextClass}>{t.expiring(remainingMinutes(s.expiresAt, now))}</span>
              </li>
            ))}
          </ul>
        </Alert>
      ) : null}
      {read.phase === "ready" && read.pending.length > 0 ? (
        <>
          <h2>{t.pendingTitle}</h2>
          <ul>
            {read.pending.map((s) => (
              <li key={s.id}>
                <Badge tone={statusTone[s.status]}>{text.sessions.status[s.status]}</Badge>{" "}
                <button type="button" onClick={() => navigate(`/requests/${encodeURIComponent(s.id)}`)}>{name(s.privilegedAccountId)}</button>{" "}
                <span className={mutedTextClass}>{t.deadline(when().format(new Date(s.expiresAt)))}</span>
              </li>
            ))}
          </ul>
        </>
      ) : null}
      {read.phase === "ready" && read.active.length > 0 ? (
        <>
          <h2>{t.activeTitle}</h2>
          <ul>
            {read.active.map((s) => (
              <li key={s.id}>
                <Badge tone={statusTone[s.status]}>{text.sessions.status[s.status]}</Badge>{" "}
                <button type="button" onClick={() => navigate(`/sessions/${encodeURIComponent(s.id)}`)}>{name(s.privilegedAccountId)}</button>{" "}
                <span className={mutedTextClass}>{s.protocol.toUpperCase()} · {when().format(new Date(s.expiresAt))}</span>
              </li>
            ))}
          </ul>
        </>
      ) : null}
      <div className={portalActionsClass}>
        <Button type="button" variant="secondary" onClick={() => navigate("/requests")}>{text.nav.requests}</Button>
      </div>
      <p className={mutedTextClass}>{t.loginApproval}</p>
    </section>
  );
}
