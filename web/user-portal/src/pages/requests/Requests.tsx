import { FormEvent, useCallback, useEffect, useId, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router";
import { Alert, Badge, Button, Input, Select, Textarea, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { conditionsProblem, whyClosed } from "../../shared/conditions";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import type { Catalogue, UsableAccount } from "../resources/catalogue";
import { CatalogueProblem } from "../resources/CatalogueProblem";
import { loadPage, statusTone, validSession, type MySession } from "../sessions/sessions";
import { timelineOf } from "./timeline";
import { portalCardClass, portalFieldClass, portalFieldErrorClass, portalFormClass, portalLinkButtonClass, portalRequestClass, portalRequestListClass, portalRequestsClass, portalResourcesClass, portalSearchClass, portalSectionHeadClass, portalTimelineClass } from "../../app/portal-classes";

// The portal's access requests (ADR-0075, UP-03): a request on an account of the caller's
// catalogue (POST /sessions), with its justification, its duration and, when the account requires
// approval, its reference; then the caller's requests and the steps each went through. The form
// helps; the Broker decides everything — policy, approver, duration, reference format (ADR-0067,
// ADR-0138). One request per click, never replayed on its own: an answer that may hide a recorded
// request says to look at the list before trying again (ADR-0075 § 6). No break-glass here: an
// emergency derogation stays in the Admin UI (renversable).

export const JustificationMin = 10;
export const DurationMax = 480;
export const TicketMax = 128;

type Outcome = { tone: "success" | "info" | "warning" | "danger"; message: string };
type Field = "account" | "justification" | "duration" | "ticket";

function submitProblem(err: unknown): Outcome {
  const t = text.requests.errors;
  if (!(err instanceof ApiError)) return { tone: "warning", message: t.ambiguous };
  const closed = conditionsProblem(err);
  if (closed) return { tone: "warning", message: closed };
  switch (err.status) {
    case 400: return { tone: "danger", message: t.ticketFormat };
    case 401: return { tone: "warning", message: text.catalogue.expired };
    case 403: return { tone: "danger", message: t.forbidden };
    case 404: return { tone: "danger", message: t.notFound };
    case 409: return { tone: "danger", message: t.notPinned };
    case 429: return { tone: "warning", message: err.retryAfter ? t.tooFast(err.retryAfter) : t.tooManyPending };
    case 503: return { tone: "danger", message: t.unavailable };
    default: return { tone: "warning", message: t.ambiguous };
  }
}

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

export function Requests({ api, requester, catalogue, onSignOut, onSessions }: {
  api: Api;
  requester: string;
  catalogue: Catalogue;
  onSignOut: () => void;
  onSessions: () => void;
}) {
  const navigate = useNavigate();
  const [filter, setFilter] = useState("pending_approval");
  const [list, setList] = useState<{ phase: "loading" } | { phase: "ready"; sessions: MySession[]; next: string } | { phase: "unavailable" }>({ phase: "loading" });
  const inFlight = useRef<AbortController | null>(null);

  const load = useCallback((status: string) => {
    inFlight.current?.abort();
    const ctl = new AbortController();
    inFlight.current = ctl;
    setList({ phase: "loading" });
    loadPage(api, requester, status, "", ctl.signal)
      .then((page) => { if (!ctl.signal.aborted) setList(page ? { phase: "ready", ...page } : { phase: "unavailable" }); })
      .catch(() => { if (!ctl.signal.aborted) setList({ phase: "unavailable" }); });
  }, [api, requester]);

  useEffect(() => {
    load(filter);
    return () => inFlight.current?.abort();
  }, [load, filter]);

  const names = new Map(catalogue.status === "ready" ? catalogue.accounts.map((a) => [a.id, a.name] as const) : []);

  return (
    <div className={portalRequestsClass}>
      <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-request-title">
        <h1 id="portal-request-title">{text.requests.title}</h1>
        <p className={mutedTextClass}>{text.requests.intro}</p>
        {catalogue.status === "loading" ? <p role="status">{text.resources.loading}</p> : null}
        {catalogue.status === "ready" && catalogue.accounts.length === 0 ? <p role="status">{text.resources.empty}</p> : null}
        {catalogue.status === "ready" && catalogue.accounts.length > 0 ? (
          <RequestForm api={api} requester={requester} accounts={catalogue.accounts} truncated={catalogue.truncated} onRecorded={() => load(filter)} onSessions={onSessions} />
        ) : null}
        {catalogue.status !== "loading" && catalogue.status !== "ready" ? <CatalogueProblem status={catalogue.status} onSignOut={onSignOut} /> : null}
      </section>

      <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-requests-list-title" aria-busy={list.phase === "loading"}>
        <div className={portalSectionHeadClass}>
          <h2 id="portal-requests-list-title">{text.requests.listTitle}</h2>
          <Button type="button" variant="secondary" disabled={list.phase === "loading"} onClick={() => load(filter)}>{text.resources.reload}</Button>
        </div>
        <label className={portalSearchClass}>
          <span>{text.requests.filter}</span>
          <Select value={filter} onChange={(e) => setFilter(e.target.value)}>
            <option value="pending_approval">{text.sessions.status.pending_approval}</option>
            <option value="denied">{text.sessions.status.denied}</option>
            <option value="">{text.requests.all}</option>
          </Select>
        </label>
        {list.phase === "loading" ? <p role="status">{text.requests.loading}</p> : null}
        {list.phase === "unavailable" ? <Alert tone="danger">{text.sessions.errors.listUnavailable}</Alert> : null}
        {list.phase === "ready" && list.sessions.length === 0 ? <p role="status">{text.requests.empty}</p> : null}
        {list.phase === "ready" && list.sessions.length > 0 ? (
          <ol className={portalRequestListClass} aria-label={text.requests.listTitle}>
            {list.sessions.map((s) => (
              <li key={s.id} className={portalRequestClass}>
                <h3>
                  {names.get(s.privilegedAccountId) || s.privilegedAccountId}{" "}
                  <Badge tone={statusTone[s.status]}>{text.sessions.status[s.status]}</Badge>
                </h3>
                <p><span className={mutedTextClass}>{text.sessions.sessionId}</span> <code>{s.id}</code>{s.ticket ? <> · <span className={mutedTextClass}>{text.requests.reference}</span> <code>{s.ticket}</code></> : null}</p>
                <p>{s.justification || "—"}</p>
                <button type="button" className={portalLinkButtonClass} onClick={() => navigate(`/requests/${encodeURIComponent(s.id)}`)}>{text.requests.follow}</button>
                <ol className={portalTimelineClass} aria-label={text.requests.timelineLabel(s.id)}>
                  {timelineOf(s).map((step, i) => (
                    <li key={i} aria-current={step.current ? "step" : undefined}>
                      {text.requests.step[step.kind]}
                      {step.at ? <> <time dateTime={step.at}>{when().format(new Date(step.at))}</time></> : null}
                    </li>
                  ))}
                </ol>
              </li>
            ))}
          </ol>
        ) : null}
        {list.phase === "ready" && list.next ? <p className={mutedTextClass}>{text.requests.moreInSessions}</p> : null}
      </section>
    </div>
  );
}

function RequestForm({ api, requester, accounts, truncated, onRecorded, onSessions }: {
  api: Api;
  requester: string;
  accounts: UsableAccount[];
  truncated: boolean;
  onRecorded: () => void;
  onSessions: () => void;
}) {
  const [searchParams] = useSearchParams();
  const requestedAccount = searchParams.get("account") ?? "";
  const initialAccount = accounts.some((a) => a.id === requestedAccount) ? requestedAccount : "";
  const ids = { account: useId(), justification: useId(), duration: useId(), ticket: useId() };
  const [f, setF] = useState({ account: initialAccount, justification: "", duration: "60", ticket: "" });
  const [invalid, setInvalid] = useState<Partial<Record<Field, string>>>({});
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const [sending, setSending] = useState(false);
  const lock = useRef(false);
  const account = accounts.find((a) => a.id === f.account);

  const set = (k: Field) => (e: { target: { value: string } }) => {
    setF((x) => ({ ...x, [k]: e.target.value }));
    setInvalid(({ [k]: _gone, ...rest }) => rest);
  };

  function validate(): Partial<Record<Field, string>> {
    const p: Partial<Record<Field, string>> = {};
    const e = text.requests.invalid;
    if (!account) p.account = e.account;
    if (f.justification.trim().length < JustificationMin) p.justification = e.justification(JustificationMin);
    const d = Number(f.duration);
    if (!/^\d+$/.test(f.duration) || d < 1 || d > DurationMax) p.duration = e.duration(DurationMax);
    if (account?.approvalRequired && !f.ticket.trim()) p.ticket = e.ticket;
    return p;
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (lock.current) return;
    const problems = validate();
    setInvalid(problems);
    if (Object.keys(problems).length > 0 || !account) return;
    lock.current = true;
    setSending(true);
    setOutcome(null);
    try {
      const body = {
        targetAccountId: account.id,
        protocol: account.protocol, // the account's: the Broker refuses any other
        justification: f.justification.trim(),
        durationMinutes: Number(f.duration),
        ...(account.approvalRequired ? { ticket: f.ticket.trim() } : {}),
      };
      const s = validSession(await api.request<unknown>("POST", "/sessions", body));
      if (!s || s.requestedBy !== requester || s.privilegedAccountId !== account.id) {
        // Something was answered 2xx, but not a session of this caller on this account: the
        // request may be recorded. Say so, and let the list tell.
        setOutcome({ tone: "warning", message: text.requests.errors.ambiguous });
      } else {
        setF({ account: f.account, justification: "", duration: f.duration, ticket: "" });
        setOutcome(
          s.status === "active" ? { tone: "success", message: text.requests.granted(when().format(new Date(s.expiresAt))) }
            : s.status === "pending_approval" ? { tone: "info", message: text.requests.pending(when().format(new Date(s.expiresAt))) }
              : { tone: "danger", message: text.requests.deniedAtOnce },
        );
      }
      onRecorded();
    } catch (err) {
      setOutcome(submitProblem(err));
      if (!(err instanceof ApiError) || (err.status >= 500 && err.status !== 503)) onRecorded();
    } finally {
      lock.current = false;
      setSending(false);
    }
  }

  const describedBy = (k: Field, help?: string) => [help, invalid[k] ? `${ids[k]}-error` : undefined].filter(Boolean).join(" ") || undefined;
  const fieldError = (k: Field) => (invalid[k] ? <p id={`${ids[k]}-error`} className={portalFieldErrorClass}>{invalid[k]}</p> : null);

  return (
    <form className={portalFormClass} onSubmit={submit} noValidate aria-describedby={truncated ? `${ids.account}-truncated` : undefined}>
      {truncated ? <p id={`${ids.account}-truncated`} className={mutedTextClass}>{text.requests.truncated}</p> : null}
      <div className={portalFieldClass}>
        <label htmlFor={ids.account}>{text.requests.account}</label>
        <Select id={ids.account} value={f.account} onChange={set("account")} aria-invalid={!!invalid.account} aria-describedby={describedBy("account")}>
          <option value="">{text.requests.chooseAccount}</option>
          {accounts.map((a) => <option key={a.id} value={a.id}>{`${a.name || a.id} — ${a.protocol}${a.approvalRequired ? ` — ${text.requests.withApproval}` : ""}${a.unmet ? ` — ${text.conditions.closed}` : ""}`}</option>)}
        </Select>
        {account?.unmet ? <p className={mutedTextClass}>{text.conditions.now(whyClosed(account.unmet))}</p> : null}
        {fieldError("account")}
      </div>
      <div className={portalFieldClass}>
        <label htmlFor={ids.justification}>{text.requests.justification}</label>
        <Textarea id={ids.justification} value={f.justification} onChange={set("justification")} rows={3} maxLength={1000} aria-invalid={!!invalid.justification} aria-describedby={describedBy("justification", `${ids.justification}-help`)} />
        <p id={`${ids.justification}-help`} className={mutedTextClass}>{text.requests.justificationHelp(JustificationMin)}</p>
        {fieldError("justification")}
      </div>
      <div className={portalFieldClass}>
        <label htmlFor={ids.duration}>{text.requests.duration}</label>
        <Input id={ids.duration} inputMode="numeric" value={f.duration} onChange={set("duration")} aria-invalid={!!invalid.duration} aria-describedby={describedBy("duration", `${ids.duration}-help`)} />
        <p id={`${ids.duration}-help`} className={mutedTextClass}>{text.requests.durationHelp(DurationMax)}</p>
        {fieldError("duration")}
      </div>
      {account?.approvalRequired ? (
        <div className={portalFieldClass}>
          <label htmlFor={ids.ticket}>{text.requests.ticket}</label>
          <Input id={ids.ticket} value={f.ticket} onChange={set("ticket")} maxLength={TicketMax} autoComplete="off" spellCheck={false} aria-invalid={!!invalid.ticket} aria-describedby={describedBy("ticket", `${ids.ticket}-help`)} />
          <p id={`${ids.ticket}-help`} className={mutedTextClass}>{text.requests.ticketHelp}</p>
          {fieldError("ticket")}
        </div>
      ) : null}
      {outcome ? (
        <Alert tone={outcome.tone}>
          {outcome.message}
          {outcome.tone === "success" ? <>{" "}<Button type="button" variant="ghost" onClick={onSessions}>{text.requests.toSessions}</Button></> : null}
        </Alert>
      ) : null}
      <div>
        <Button type="submit" variant="primary" disabled={sending}>{sending ? text.requests.sending : text.requests.submit}</Button>
      </div>
    </form>
  );
}
