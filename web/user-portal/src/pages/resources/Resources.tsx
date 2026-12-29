import { useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router";
import { Alert, Badge, Button, Input, Select, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow, mutedTextClass } from "@openbastion/ui";
import { whyClosed } from "../../shared/conditions";
import { text } from "../../shared/text";
import { matches, type Catalogue } from "./catalogue";
import { CatalogueProblem } from "./CatalogueProblem";
import { useFavorites } from "./favorites";
import { loadPage, type MySession } from "../sessions/sessions";
import type { UsableAccount } from "./catalogue";
import type { Api } from "../../shared/api";
import { ResumeSessionAction } from "../sessions/ResumeSessionAction";
import { portalCardTitleButtonClass, portalCountClass, portalFavoriteFilterClass, portalPageClass, portalProtocolFilterClass, portalResourceCardClass, portalResourceCardFootClass, portalResourceCardHeadClass, portalResourceControlsClass, portalResourceGridClass, portalSearchClass, portalSectionHeadClass, portalSegmentButtonClass, portalSegmentedClass, portalStarButtonClass, portalTableActionsClass, portalTableCardClass, portalTableContainerClass } from "../../app/portal-classes";

const protocols = ["ssh", "rdp", "vnc", "postgresql", "mysql", "redis", "mongodb", "sqlserver", "kubernetes"] as const;
type View = "cards" | "table";

export function Resources({ api, requester, catalogue, onReload, onSignOut }: { api: Api; requester: string; catalogue: Catalogue; onReload: () => void; onSignOut: () => void }) {
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const favorites = useFavorites(requester);
  const [view, setView] = useState<View>("table");
  const [sessions, setSessions] = useState<MySession[]>([]);
  const [sessionRead, setSessionRead] = useState<"loading" | "ready" | "unavailable">("loading");
  const query = params.get("q") ?? "";
  const protocol = params.get("protocol") ?? "";
  const favoritesOnly = params.get("favorites") === "true";
  const loading = catalogue.status === "loading";

  // « / » hors d'un champ de saisie amène le focus sur la recherche (fiche 02 de la proposition UI/UX).
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.ctrlKey || event.metaKey || event.altKey || event.defaultPrevented) return;
      const target = event.target as HTMLElement | null;
      if (target && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))) return;
      const search = document.getElementById("portal-resource-search");
      if (!search) return;
      event.preventDefault();
      search.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  useEffect(() => {
    if (catalogue.status !== "ready") return;
    const catalogueIds = new Set(catalogue.accounts.map((a) => a.id));
    favorites.reconcile(catalogueIds, !catalogue.truncated);
  }, [catalogue, favorites.reconcile]);

  useEffect(() => {
    const ctl = new AbortController();
    setSessionRead("loading");
    Promise.all([
      loadPage(api, requester, "active", "", ctl.signal),
      loadPage(api, requester, "pending_approval", "", ctl.signal),
    ]).then((pages) => {
      if (ctl.signal.aborted) return;
      if (pages.some((p) => p === null)) { setSessionRead("unavailable"); return; }
      setSessions(pages.flatMap((p) => p?.sessions ?? []));
      setSessionRead("ready");
    }).catch(() => { if (!ctl.signal.aborted) setSessionRead("unavailable"); });
    return () => ctl.abort();
  }, [api, requester]);

  const sessionByAccount = useMemo(() => {
    const result = new Map<string, MySession>();
    for (const s of sessions) {
      const previous = result.get(s.privilegedAccountId);
      if (!previous || (s.status === "active" && previous.status !== "active")) result.set(s.privilegedAccountId, s);
    }
    return result;
  }, [sessions]);

  const shown = useMemo(() => catalogue.status === "ready" ? catalogue.accounts.filter((a) =>
    matches(a, query) && (!protocol || a.protocol === protocol) && (!favoritesOnly || favorites.ids.has(a.id)),
  ) : [], [catalogue, query, protocol, favoritesOnly, favorites.ids]);

  const updateParam = (name: string, value: string) => {
    const next = new URLSearchParams(params);
    if (value) next.set(name, value); else next.delete(name);
    setParams(next, { replace: false });
  };
  const clearFilters = () => setParams(new URLSearchParams(), { replace: false });
  const actionFor = (account: UsableAccount) => {
    const session = sessionByAccount.get(account.id);
    if (session?.status === "active") {
      if (session.protocol === account.protocol && (protocols as readonly string[]).includes(account.protocol)) {
        return { kind: "resume" as const, label: text.resources.resume, session };
      }
      return { kind: "none" as const, label: text.resources.actionUnavailable };
    }
    if (session?.status === "pending_approval") return { kind: "navigate" as const, label: text.resources.viewRequest, path: "/requests" };
    return { kind: "navigate" as const, label: text.resources.requestAccess, path: `/requests?account=${encodeURIComponent(account.id)}` };
  };
  const renderAction = (account: UsableAccount) => {
    const action = actionFor(account);
    // Seule la reprise d'une session ouverte est l'action principale ; demander l'accès
    // ou suivre une demande restent secondaires (maquette 02, proposition UI/UX).
    if (sessionRead !== "ready") return <Button type="button" variant={action.kind === "resume" ? "primary" : "secondary"} disabled>{action.label}</Button>;
    if (action.kind === "resume") return <ResumeSessionAction api={api} session={action.session} accountName={account.name || account.id} />;
    if (action.kind === "none") return <span className={mutedTextClass}>{action.label}</span>;
    return <Button type="button" variant="secondary" onClick={() => navigate(action.path)}>{action.label}</Button>;
  };

  const closedNow = (account: UsableAccount) => account.unmet ? <>{" "}<Badge tone="warning">{text.conditions.closed}</Badge> <span className={mutedTextClass}>{whyClosed(account.unmet)}</span></> : null;

  return (
    <section className={portalPageClass} aria-labelledby="portal-resources-title" aria-busy={loading}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-resources-title">{text.resources.title}</h1>
        <Button type="button" variant="secondary" onClick={onReload} disabled={loading}>{text.resources.reload}</Button>
      </div>
      <p className={mutedTextClass}>{text.resources.intro}</p>
      {loading ? <p role="status">{text.resources.loading}</p> : null}
      {catalogue.status === "ready" ? (
        <>
          {catalogue.truncated ? <Alert tone="warning">{text.resources.truncated}</Alert> : null}
          {!favorites.persistent ? <p className={mutedTextClass} role="status">{text.resources.storageMemory}</p> : null}
          {catalogue.accounts.length === 0 ? <p role="status">{text.resources.empty}</p> : (
            <>
              <div className={portalResourceControlsClass}>
                <div className={portalSearchClass} role="search">
                  <label htmlFor="portal-resource-search">{text.resources.search}</label>
                  <Input id="portal-resource-search" type="search" aria-keyshortcuts="/" value={query} maxLength={200} autoComplete="off" spellCheck={false} onChange={(e) => updateParam("q", e.target.value)} />
                </div>
                <label className={portalProtocolFilterClass}>
                  <span>{text.resources.protocol}</span>
                  <Select value={protocol} onChange={(e) => updateParam("protocol", e.target.value)}>
                    <option value="">{text.resources.all}</option>
                    {protocols.map((p) => <option key={p} value={p}>{p.toUpperCase()}</option>)}
                  </Select>
                </label>
                <label className={portalFavoriteFilterClass}>
                  <input type="checkbox" checked={favoritesOnly} onChange={(e) => updateParam("favorites", e.target.checked ? "true" : "")} />
                  {text.resources.favoritesOnly}
                </label>
                <div className={portalSegmentedClass} role="group" aria-label={text.resources.viewTable}>
                  <Button type="button" variant="ghost" className={portalSegmentButtonClass} aria-pressed={view === "cards"} onClick={() => setView("cards")}>{text.resources.viewCards}</Button>
                  <Button type="button" variant="ghost" className={portalSegmentButtonClass} aria-pressed={view === "table"} onClick={() => setView("table")}>{text.resources.viewTable}</Button>
                </div>
              </div>
              <p role="status" className={`${mutedTextClass} ${portalCountClass}`}>{text.resources.shown(shown.length, catalogue.accounts.length)}</p>
              {shown.length === 0 ? <div><p role="status">{query ? text.resources.noMatch : text.resources.noResults}</p><Button type="button" variant="ghost" onClick={clearFilters}>{text.resources.clearFilters}</Button></div> : null}
              {view === "cards" && shown.length > 0 ? (
                <div className={portalResourceGridClass}>
                  {shown.map((account) => {
                    const favorite = favorites.ids.has(account.id);
                    return <article className={portalResourceCardClass} key={account.id}>
                      <div className={portalResourceCardHeadClass}>
                        <h2><button type="button" className={portalCardTitleButtonClass} onClick={() => navigate(`/resources/${encodeURIComponent(account.id)}`)}>{account.name || account.id}</button></h2>
                        <Button type="button" variant="ghost" className={portalStarButtonClass} aria-pressed={favorite} aria-label={favorite ? text.resources.unfavorite : text.resources.favorite} onClick={() => favorites.toggle(account.id)}>{favorite ? "★" : "☆"}</Button>
                      </div>
                      <code>{account.id}</code>
                      <div className={portalResourceCardFootClass} data-slot="resource-card-foot">
                        <p><Badge tone="neutral">{account.protocol.toUpperCase()}</Badge>{account.approvalRequired ? <>{" "}<Badge tone="warning">{text.resources.approvalRequired}</Badge></> : null}{closedNow(account)}</p>
                        {renderAction(account)}
                      </div>
                    </article>;
                  })}
                </div>
              ) : null}
              {view === "table" && shown.length > 0 ? (
                <div className={portalTableCardClass}>
                  <Table containerClassName={portalTableContainerClass}>
                    <TableCaption>{text.resources.caption}</TableCaption>
                    <TableHeader><TableRow><TableHead>{text.resources.name}</TableHead><TableHead>{text.resources.id}</TableHead><TableHead>{text.resources.protocol}</TableHead><TableHead>{text.resources.approval}</TableHead><TableHead>{text.resources.favorite}</TableHead><TableHead>{text.sessions.actions}</TableHead></TableRow></TableHeader>
                    <TableBody>{shown.map((a) => {
                      const favorite = favorites.ids.has(a.id);
                      return <TableRow key={a.id}>
                        <TableCell>{a.name ? <button type="button" className={portalCardTitleButtonClass} onClick={() => navigate(`/resources/${encodeURIComponent(a.id)}`)}>{a.name}</button> : "—"}</TableCell><TableCell><code>{a.id}</code></TableCell><TableCell>{a.protocol}</TableCell>
                        <TableCell>{a.approvalRequired ? <Badge tone="warning">{text.resources.approvalRequired}</Badge> : <Badge tone="neutral">{text.resources.approvalNone}</Badge>}{closedNow(a)}</TableCell>
                        <TableCell><Button type="button" variant="ghost" className={portalStarButtonClass} aria-pressed={favorite} aria-label={favorite ? text.resources.unfavorite : text.resources.favorite} onClick={() => favorites.toggle(a.id)}>{favorite ? "★" : "☆"}</Button></TableCell>
                        <TableCell className={portalTableActionsClass}>{renderAction(a)}</TableCell>
                      </TableRow>;
                    })}</TableBody>
                  </Table>
                </div>
              ) : null}
              {sessionRead === "unavailable" ? <p className={mutedTextClass}>{text.resources.actionUnavailable}</p> : null}
            </>
          )}
        </>
      ) : null}
      {catalogue.status !== "loading" && catalogue.status !== "ready" ? <CatalogueProblem status={catalogue.status} onSignOut={onSignOut} /> : null}
    </section>
  );
}
