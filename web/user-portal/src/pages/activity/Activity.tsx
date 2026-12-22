import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, Select, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { loadActivity, type Activity as ActivityPage, type ActivitySpan } from "./activity";
import { portalCardClass, portalResourcesClass, portalSearchClass, portalSectionHeadClass } from "../../app/portal-classes";

// The portal's activity (ADR-0163, UP-06): what the caller did, and the logins refused under their
// name, over the last 7 or 30 days. The page says what is not there: other people's gestures on
// the caller's objects, and the refusals beyond their budget (§ 2). Read only.

type View = { phase: "loading" } | { phase: "ready"; page: ActivityPage } | { phase: "expired" } | { phase: "busy"; retryAfter?: number } | { phase: "period" } | { phase: "unavailable" };

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "medium" });

// systemNow is a module constant: a default written in the parameters would be a new function at
// each render, and the read that depends on it would start again at each render, forever.
const systemNow = () => Date.now();

export function Activity({ api, onSignOut, now = systemNow }: { api: Api; onSignOut: () => void; now?: () => number }) {
  const [span, setSpan] = useState<ActivitySpan>(7);
  const [view, setView] = useState<View>({ phase: "loading" });
  const inFlight = useRef<AbortController | null>(null);

  const load = useCallback((s: ActivitySpan) => {
    inFlight.current?.abort();
    const ctl = new AbortController();
    inFlight.current = ctl;
    setView({ phase: "loading" });
    loadActivity(api, s, now(), ctl.signal)
      .then((page) => { if (!ctl.signal.aborted) setView(page ? { phase: "ready", page } : { phase: "unavailable" }); })
      .catch((err) => {
        if (ctl.signal.aborted) return;
        if (!(err instanceof ApiError)) return setView({ phase: "unavailable" });
        if (err.status === 401) return setView({ phase: "expired" });
        if (err.status === 429) return setView({ phase: "busy", retryAfter: err.retryAfter });
        if (err.status === 400) return setView({ phase: "period" });
        setView({ phase: "unavailable" });
      });
  }, [api, now]);

  useEffect(() => {
    load(span);
    return () => inFlight.current?.abort();
  }, [load, span]);

  const t = text.activity;
  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-activity-title" aria-busy={view.phase === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-activity-title">{t.title}</h1>
        <Button type="button" variant="secondary" disabled={view.phase === "loading"} onClick={() => load(span)}>{text.resources.reload}</Button>
      </div>
      <p className={mutedTextClass}>{t.intro}</p>
      <label className={portalSearchClass}>
        <span>{t.period}</span>
        <Select value={String(span)} onChange={(e) => setSpan(e.target.value === "30" ? 30 : 7)}>
          <option value="7">{t.days(7)}</option>
          <option value="30">{t.days(30)}</option>
        </Select>
      </label>
      <Alert tone="info">{t.notThere}</Alert>
      {view.phase === "loading" ? <p role="status">{t.loading}</p> : null}
      {view.phase === "expired" ? (
        <Alert tone="warning">{text.catalogue.expired}{" "}<Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert>
      ) : null}
      {view.phase === "busy" ? <Alert tone="warning">{t.busy(view.retryAfter)}</Alert> : null}
      {view.phase === "period" ? <Alert tone="warning">{t.period400}</Alert> : null}
      {view.phase === "unavailable" ? <Alert tone="danger">{t.unavailable}</Alert> : null}
      {view.phase === "ready" && view.page.truncated ? <Alert tone="warning">{t.truncated(span)}</Alert> : null}
      {view.phase === "ready" && view.page.events.length === 0 ? <p role="status">{t.empty(span)}</p> : null}
      {view.phase === "ready" && view.page.events.length > 0 ? (
        <Table>
          <TableCaption>{t.caption(span)}</TableCaption>
          <TableHeader>
            <TableRow><TableHead>{t.at}</TableHead><TableHead>{t.action}</TableHead><TableHead>{t.result}</TableHead><TableHead>{t.on}</TableHead></TableRow>
          </TableHeader>
          <TableBody>
            {view.page.events.map((e) => (
              <TableRow key={e.id}>
                <TableCell><time dateTime={e.at}>{when().format(new Date(e.at))}</time></TableCell>
                <TableCell>{t.actions[e.action] ?? <code>{e.action}</code>}</TableCell>
                <TableCell>{e.result === "success" ? <Badge tone="success">{t.success}</Badge> : <Badge tone="danger">{t.failure}</Badge>}</TableCell>
                <TableCell>{t.resourceTypes[e.resourceType] ?? e.resourceType} <code>{e.resourceId}</code></TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      ) : null}
    </section>
  );
}
