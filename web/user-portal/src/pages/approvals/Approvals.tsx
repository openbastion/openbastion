import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, CommandReviews, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { conditionsProblem } from "../../shared/conditions";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { validSession, type MySession } from "../sessions/sessions";
import { loadApprovals } from "./approvals";
import { portalCardClass, portalActionsClass, portalConfirmClass, portalIdentityClass, portalRequestClass, portalRequestListClass, portalRequestTitleClass, portalResourcesClass, portalSectionHeadClass } from "../../app/portal-classes";

// The portal's approvals (ADR-0075, UP-06): the requests the caller can decide, and a decision on
// each after a confirmation that names the request and says what follows. One request per click,
// never replayed on its own; an answer that does not say what happened reads the list again
// (ADR-0075 § 5 and § 6). The page is offered to everyone: who may decide is the server's answer —
// an empty list — not a role read in the token.

type Decision = "approve" | "reject";
type Notice = { tone: "success" | "info" | "warning" | "danger"; message: string };
type List = { phase: "loading" } | { phase: "ready"; requests: MySession[]; truncated: boolean } | { phase: "expired" } | { phase: "unavailable" };

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

function decisionProblem(err: unknown): Notice {
  const t = text.approvals.errors;
  if (!(err instanceof ApiError)) return { tone: "warning", message: t.ambiguous };
  const closed = conditionsProblem(err);
  if (closed) return { tone: "warning", message: closed };
  switch (err.status) {
    case 401: return { tone: "warning", message: text.catalogue.expired };
    case 403: return { tone: "danger", message: t.forbidden };
    case 404: return { tone: "warning", message: t.gone };
    case 409: return { tone: "warning", message: t.alreadyDecided };
    case 429: return { tone: "warning", message: text.sessions.errors.tooMany(err.retryAfter) };
    case 503: return { tone: "danger", message: t.unavailable };
    default: return { tone: "warning", message: t.ambiguous };
  }
}

export function Approvals({ api, me, onSignOut }: { api: Api; me: string; onSignOut: () => void }) {
  const [list, setList] = useState<List>({ phase: "loading" });
  const [confirming, setConfirming] = useState<{ id: string; decision: Decision } | null>(null);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);
  const inFlight = useRef<AbortController | null>(null);
  const lock = useRef(false);

  const load = useCallback(() => {
    inFlight.current?.abort();
    const ctl = new AbortController();
    inFlight.current = ctl;
    setList({ phase: "loading" });
    loadApprovals(api, me, ctl.signal)
      .then((page) => { if (!ctl.signal.aborted) setList(page ? { phase: "ready", ...page } : { phase: "unavailable" }); })
      .catch((err) => { if (!ctl.signal.aborted) setList(err instanceof ApiError && err.status === 401 ? { phase: "expired" } : { phase: "unavailable" }); });
  }, [api, me]);

  useEffect(() => {
    load();
    return () => inFlight.current?.abort();
  }, [load]);

  async function decide(s: MySession, decision: Decision) {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setNotice(null);
    try {
      const decided = validSession(await api.request<unknown>("POST", `/sessions/${encodeURIComponent(s.id)}/${decision}`));
      const expected = decision === "approve" ? "active" : "denied";
      setConfirming(null);
      if (decided && decided.id === s.id && decided.status === expected) {
        setNotice({ tone: "success", message: decision === "approve" ? text.approvals.approved(s.id) : text.approvals.rejected(s.id) });
        setList((l) => (l.phase === "ready" ? { ...l, requests: l.requests.filter((x) => x.id !== s.id) } : l));
      } else {
        setNotice({ tone: "warning", message: text.approvals.errors.ambiguous });
        load();
      }
    } catch (err) {
      setConfirming(null);
      setNotice(decisionProblem(err));
      // The list says what is still to decide: after a 409 or a 404, or an answer that does not
      // say whether the decision was taken. Never the decision itself, sent again.
      if (!(err instanceof ApiError) || [404, 409].includes(err.status) || (err.status >= 500 && err.status !== 503)) load();
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }

  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-approvals-title" aria-busy={list.phase === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-approvals-title">{text.approvals.title}</h1>
        <Button type="button" variant="secondary" disabled={list.phase === "loading" || busy} onClick={load}>{text.resources.reload}</Button>
      </div>
      <p className={mutedTextClass}>{text.approvals.intro}</p>
      {/* First: a command waits five minutes at most, a session longer (ADR-0228). */}
      <CommandReviews api={api} me={me} labels={text.commandReviews} locale={localeCode()} onSignOut={onSignOut} signInAgain={text.catalogue.signInAgain} className="grid min-w-0 gap-3 rounded-lg border border-edge p-4" />
      {notice ? <Alert tone={notice.tone}>{notice.message}</Alert> : null}
      {list.phase === "loading" ? <p role="status">{text.approvals.loading}</p> : null}
      {list.phase === "expired" ? (
        <Alert tone="warning">{text.catalogue.expired}{" "}<Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert>
      ) : null}
      {list.phase === "unavailable" ? <Alert tone="danger">{text.approvals.errors.listUnavailable}</Alert> : null}
      {list.phase === "ready" && list.truncated ? <Alert tone="warning">{text.approvals.truncated}</Alert> : null}
      {list.phase === "ready" && list.requests.length === 0 ? <p role="status">{text.approvals.empty}</p> : null}
      {list.phase === "ready" && list.requests.length > 0 ? (
        <ol className={portalRequestListClass} aria-label={text.approvals.listLabel}>
          {list.requests.map((s) => (
            <li key={s.id} className={portalRequestClass} aria-labelledby={`approval-${s.id}`}>
              <h2 id={`approval-${s.id}`} className={portalRequestTitleClass}>
                {text.approvals.requestOn(s.privilegedAccountId)}{" "}
                {s.breakGlass ? <Badge tone="warning">{text.sessions.breakGlass}</Badge> : <Badge tone="info">{text.approvals.ordinary}</Badge>}
              </h2>
              <dl className={portalIdentityClass}>
                <dt>{text.approvals.requester}</dt><dd><code>{s.requestedBy}</code></dd>
                {s.onBehalfOf ? <><dt>{text.approvals.holder}</dt><dd><code>{s.onBehalfOf}</code></dd></> : null}
                <dt>{text.resources.protocol}</dt><dd>{s.protocol}</dd>
                <dt>{text.sessions.justification}</dt><dd>{s.justification || "—"}</dd>
                {s.ticket ? <><dt>{text.requests.reference}</dt><dd><code>{s.ticket}</code></dd></> : null}
                <dt>{text.approvals.deadline}</dt><dd><time dateTime={s.expiresAt}>{when().format(new Date(s.expiresAt))}</time></dd>
                <dt>{text.sessions.sessionId}</dt><dd><code>{s.id}</code></dd>
              </dl>
              {confirming?.id === s.id ? (
                <div role="group" aria-label={text.approvals.confirmLabel(s.id)} className={portalConfirmClass}>
                  <p>{confirming.decision === "approve" ? text.approvals.confirmApprove(s.privilegedAccountId, s.onBehalfOf) : text.approvals.confirmReject(s.privilegedAccountId)}</p>
                  <Button type="button" variant={confirming.decision === "approve" ? "primary" : "danger"} disabled={busy} onClick={() => void decide(s, confirming.decision)}>
                    {busy ? text.approvals.deciding : confirming.decision === "approve" ? text.approvals.confirmApproveButton : text.approvals.confirmRejectButton}
                  </Button>
                  <Button type="button" variant="ghost" disabled={busy} onClick={() => setConfirming(null)}>{text.sessions.cancel}</Button>
                </div>
              ) : (
                <div className={portalActionsClass}>
                  <Button type="button" variant="primary" disabled={busy} aria-label={text.approvals.approveLabel(s.id)} onClick={() => { setConfirming({ id: s.id, decision: "approve" }); setNotice(null); }}>{text.approvals.approve}</Button>
                  <Button type="button" variant="ghost" disabled={busy} aria-label={text.approvals.rejectLabel(s.id)} onClick={() => { setConfirming({ id: s.id, decision: "reject" }); setNotice(null); }}>{text.approvals.reject}</Button>
                </div>
              )}
            </li>
          ))}
        </ol>
      ) : null}
    </section>
  );
}
