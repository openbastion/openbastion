import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { loadProfile, type Profile as ProfileData } from "./profile";

// The portal's profile (ADR-0163 § 4, UP-06): the caller's identity as the server knows it now,
// and the state of their second factor. Read only: the portal enrolls and revokes nothing (§ 5);
// the page says where those gestures are made.

type View = { phase: "loading" } | { phase: "ready"; profile: ProfileData } | { phase: "expired" } | { phase: "unavailable" };

const when = new Intl.DateTimeFormat("fr-FR", { dateStyle: "short", timeStyle: "short" });

export function Profile({ api, me, onSignOut }: { api: Api; me: string; onSignOut: () => void }) {
  const [view, setView] = useState<View>({ phase: "loading" });
  const inFlight = useRef<AbortController | null>(null);

  const load = useCallback(() => {
    inFlight.current?.abort();
    const ctl = new AbortController();
    inFlight.current = ctl;
    setView({ phase: "loading" });
    loadProfile(api, me, ctl.signal)
      .then((profile) => { if (!ctl.signal.aborted) setView(profile ? { phase: "ready", profile } : { phase: "unavailable" }); })
      .catch((err) => { if (!ctl.signal.aborted) setView(err instanceof ApiError && err.status === 401 ? { phase: "expired" } : { phase: "unavailable" }); });
  }, [api, me]);

  useEffect(() => {
    load();
    return () => inFlight.current?.abort();
  }, [load]);

  const t = text.profile;
  return (
    <section className="ob-surface portal-resources" aria-labelledby="portal-profile-title" aria-busy={view.phase === "loading"}>
      <div className="portal-section-head">
        <h1 id="portal-profile-title">{t.title}</h1>
        <Button type="button" variant="secondary" disabled={view.phase === "loading"} onClick={load}>{text.resources.reload}</Button>
      </div>
      {view.phase === "loading" ? <p role="status">{t.loading}</p> : null}
      {view.phase === "expired" ? (
        <Alert tone="warning">{text.catalogue.expired}{" "}<Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert>
      ) : null}
      {view.phase === "unavailable" ? <Alert tone="danger">{t.unavailable}</Alert> : null}
      {view.phase === "ready" ? (
        <>
          <h2>{t.identity}</h2>
          <dl className="portal-identity">
            <dt>{t.displayName}</dt><dd>{view.profile.displayName || "—"}</dd>
            <dt>{t.username}</dt><dd><code>{view.profile.username}</code></dd>
            <dt>{t.id}</dt><dd><code>{view.profile.id}</code></dd>
            <dt>{t.source}</dt><dd>{t.sources[view.profile.identitySource]}</dd>
            <dt>{t.roles}</dt><dd>{view.profile.roles.length === 0 ? text.home.noRole : view.profile.roles.map((r) => <Badge key={r} tone="neutral">{r}</Badge>)}</dd>
          </dl>
          <h2>{t.secondFactor}</h2>
          <dl className="portal-identity">
            <dt>{t.totp}</dt><dd>{view.profile.mfa.totp ? <Badge tone="success">{t.configured}</Badge> : <Badge tone="neutral">{t.notConfigured}</Badge>}</dd>
            <dt>{t.keys}</dt><dd>{view.profile.mfa.securityKeys.length === 0 ? t.noKey : t.keyCount(view.profile.mfa.securityKeys.length)}</dd>
          </dl>
          {view.profile.mfa.securityKeys.length > 0 ? (
            <Table>
              <TableCaption>{t.keysCaption}</TableCaption>
              <TableHeader><TableRow><TableHead>{t.key}</TableHead><TableHead>{t.createdAt}</TableHead><TableHead>{t.lastUsedAt}</TableHead></TableRow></TableHeader>
              <TableBody>
                {view.profile.mfa.securityKeys.map((k, i) => (
                  <TableRow key={`${k.createdAt}-${i}`}>
                    <TableCell>{t.keyN(i + 1)}</TableCell>
                    <TableCell><time dateTime={k.createdAt}>{when.format(new Date(k.createdAt))}</time></TableCell>
                    <TableCell>{k.lastUsedAt ? <time dateTime={k.lastUsedAt}>{when.format(new Date(k.lastUsedAt))}</time> : t.neverUsed}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : null}
          <p className="ob-muted">{t.where}</p>
        </>
      ) : null}
    </section>
  );
}
