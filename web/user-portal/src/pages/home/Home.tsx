import { useEffect, useMemo, useRef, useState } from "react";
import { ScreenView } from "@openbastion/screen";
import { Alert, Badge, Button, surfaceClass } from "@openbastion/ui";
import { useNavigate } from "react-router";
import { ApiError, type Api, type Who } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import type { Catalogue } from "../resources/catalogue";
import { CatalogueProblem } from "../resources/CatalogueProblem";
import { useFavorites } from "../resources/favorites";
import { loadPage, remainingMinutes, validScreenAttach, validTicket, type MySession, type SshTicket } from "../sessions/sessions";
import { TicketPanel } from "../sessions/TicketPanel";

type SessionRead = { status: "loading" } | { status: "ready"; active: MySession[]; pending: MySession[] } | { status: "expired" | "unavailable" };
const dateTime = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

export function Home({ api, who, catalogue, accountNames, onResources, onSignOut }: { api: Api; who: Who | null; catalogue: Catalogue; accountNames: ReadonlyMap<string, string>; onResources: () => void; onSignOut: () => void }) {
  const navigate = useNavigate();
  const [read, setRead] = useState<SessionRead>({ status: "loading" });
  const [now, setNow] = useState(Date.now());
  const [ticket, setTicket] = useState<{ sessionId: string; value: SshTicket } | null>(null);
  const [screen, setScreen] = useState<{ session: MySession; attach: string } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const acting = useRef(false);

  useEffect(() => {
    // Let the catalogue and primary shell paint first; if the user immediately navigates away,
    // the secondary home-panel reads never compete with the destination's own session query.
    const ctl = new AbortController();
    const timer = window.setTimeout(() => {
      setRead({ status: "loading" });
      Promise.all([
        loadPage(api, who?.sub ?? "", "active", "", ctl.signal),
        loadPage(api, who?.sub ?? "", "pending_approval", "", ctl.signal),
      ]).then(([active, pending]) => {
        if (ctl.signal.aborted) return;
        if (!active || !pending) { setRead({ status: "unavailable" }); return; }
        setRead({ status: "ready", active: active.sessions, pending: pending.sessions });
      }).catch((err) => {
        if (ctl.signal.aborted) return;
        setRead({ status: err instanceof ApiError && err.status === 401 ? "expired" : "unavailable" });
      });
    }, 350);
    return () => { window.clearTimeout(timer); ctl.abort(); };
  }, [api, who?.sub]);

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);

  const active = useMemo(() => read.status === "ready" ? [...read.active].sort((a, b) => Date.parse(a.expiresAt) - Date.parse(b.expiresAt)) : [], [read]);
  const favoriteState = useFavorites(who?.sub ?? "");
  const favorites = useMemo(() => catalogue.status === "ready" ? catalogue.accounts.filter((a) => favoriteState.ids.has(a.id)) : [], [catalogue, favoriteState.ids]);

  async function terminateScreenSession(session: MySession) {
    await api.request<unknown>("DELETE", `/sessions/${encodeURIComponent(session.id)}`);
    setScreen(null);
    setRead((current) => current.status === "ready" ? { ...current, active: current.active.filter((item) => item.id !== session.id) } : current);
  }

  async function connect(session: MySession) {
    if (acting.current) return;
    acting.current = true;
    setBusy(session.id); setProblem(null); setTicket(null); setScreen(null);
    try {
      if (session.protocol === "ssh") {
        const value = validTicket(await api.request<unknown>("POST", `/sessions/${encodeURIComponent(session.id)}/connect`));
        if (value) setTicket({ sessionId: session.id, value });
        else setProblem(text.sessions.errors.unexpectedTicket);
      } else if (session.protocol === "rdp" || session.protocol === "vnc") {
        const value = validScreenAttach(await api.connectScreen<unknown>(session.id), session);
        if (value) setScreen({ session, attach: value.attach });
        else setProblem(text.sessions.errors.unexpectedAttach);
      }
    } catch (err) {
      setProblem(err instanceof ApiError && err.status === 401 ? text.catalogue.expired : text.sessions.errors.connectUnavailable);
    } finally { acting.current = false; setBusy(null); }
  }

  return (
    <div className="portal-home-layout">
      <section className={`${surfaceClass} portal-home`} aria-labelledby="portal-home-title">
        <h1 id="portal-home-title">{text.home.title}</h1>
        <dl className="portal-identity">
          <dt>{text.home.signedInAs}</dt><dd>{who?.username || "—"}</dd>
          <dt>{text.home.roles}</dt><dd>{who && who.roles.length > 0 ? who.roles.join(", ") : text.home.noRole}</dd>
        </dl>
        <h2>{text.home.accountsTitle}</h2>
        {catalogue.status === "loading" ? <p role="status">{text.resources.loading}</p> : null}
        {catalogue.status === "ready" ? <><p>{text.home.accounts(catalogue.accounts.length, catalogue.accounts.filter((a) => a.approvalRequired).length, catalogue.truncated)}</p><Button type="button" variant="secondary" onClick={onResources}>{text.home.seeResources}</Button></> : null}
        {catalogue.status !== "loading" && catalogue.status !== "ready" ? <CatalogueProblem status={catalogue.status} onSignOut={onSignOut} /> : null}
        <p className="ob-muted">{text.home.decides}</p>
      </section>

      <section className={`${surfaceClass} portal-resources`} aria-labelledby="portal-resume-title" aria-busy={read.status === "loading"}>
        <div className="portal-section-head"><h2 id="portal-resume-title">{text.home.activeSessions}</h2><Button type="button" variant="secondary" onClick={() => navigate("/sessions")}>{text.home.manageSessions}</Button></div>
        {read.status === "loading" ? <p role="status">{text.sessions.loading}</p> : null}
        {read.status === "expired" ? <Alert tone="warning">{text.catalogue.expired} <Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert> : null}
        {read.status === "unavailable" ? <Alert tone="danger">{text.sessions.errors.listUnavailable}</Alert> : null}
        {read.status === "ready" && active.length === 0 ? <p>{text.home.noActiveSessions}</p> : null}
        {active.map((s) => {
          const name = accountNames.get(s.privilegedAccountId) || s.privilegedAccountId;
          return <article className="portal-resume-card" key={s.id}>
            <div><h3>{name}</h3><p><Badge tone="success">{text.sessions.status.active}</Badge> {s.protocol.toUpperCase()}</p><p className="ob-muted">{text.home.sessionDeadline(remainingMinutes(s.expiresAt, now))} · {dateTime().format(new Date(s.expiresAt))}</p></div>
            <Button type="button" variant="primary" disabled={busy !== null || (s.protocol !== "ssh" && s.protocol !== "rdp" && s.protocol !== "vnc")} onClick={() => void connect(s)}>{busy === s.id ? text.sessions.connecting : s.protocol === "ssh" ? text.sessions.connect : text.sessions.openScreen}</Button>
          </article>;
        })}
        {read.status === "ready" && read.pending.length > 0 ? <div><h3>{text.home.pendingRequests}</h3><p>{read.pending.length}</p><Button type="button" variant="secondary" onClick={() => navigate("/requests")}>{text.home.viewRequests}</Button></div> : null}
        {<div><h3>{text.home.favorites}</h3>{favorites.length === 0 ? <p>{text.home.noFavorites}</p> : <ul className="portal-home-favorites">{favorites.map((a) => <li key={a.id}><button type="button" onClick={() => navigate(`/resources?q=${encodeURIComponent(a.id)}&favorites=true`)}>{a.name || a.id}</button> <Badge>{a.protocol.toUpperCase()}</Badge></li>)}</ul>}{!favoriteState.persistent ? <p className="ob-muted">{text.home.storageMemory}</p> : null}</div>}
        {problem ? <Alert tone="danger">{problem}</Alert> : null}
        {ticket ? <TicketPanel sessionId={ticket.sessionId} ticket={ticket.value} onDone={() => setTicket(null)} /> : null}
        {screen ? <section className="portal-screen" aria-label={text.sessions.screenTitle(accountNames.get(screen.session.privilegedAccountId) || screen.session.privilegedAccountId)}><ScreenView attach={screen.attach} text={text.screen} onReconnect={() => void connect(screen.session)} onClose={() => setScreen(null)} hud={{ account: accountNames.get(screen.session.privilegedAccountId) || screen.session.privilegedAccountId, protocol: screen.session.protocol as "rdp" | "vnc", expiresAt: screen.session.expiresAt, onTerminate: () => terminateScreenSession(screen.session) }} /></section> : null}
      </section>
    </div>
  );
}
