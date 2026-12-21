import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, surfaceClass, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { MyDevices } from "./MyDevices";
import { MyRecoveryCodes } from "./MyRecoveryCodes";
import { loadProfile, type Profile as ProfileData } from "./profile";
import { portalIdentityClass, portalResourcesClass, portalSectionHeadClass } from "../../app/portal-classes";

// The portal's profile (ADR-0163 § 4, UP-06): the caller's identity as the server knows it now,
// and the state of their second factor. The portal enrolls and revokes nothing (§ 5); the page says
// where those gestures are made. Its gestures: naming a key (ADR-0175, MyDevices) and
// generating recovery codes behind a proof of the factor (ADR-0177, MyRecoveryCodes).

type View = { phase: "loading" } | { phase: "ready"; profile: ProfileData } | { phase: "expired" } | { phase: "unavailable" };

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
    <section className={`${surfaceClass} ${portalResourcesClass}`} aria-labelledby="portal-profile-title" aria-busy={view.phase === "loading"}>
      <div className={portalSectionHeadClass}>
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
          <dl className={portalIdentityClass}>
            <dt>{t.displayName}</dt><dd>{view.profile.displayName || "—"}</dd>
            <dt>{t.username}</dt><dd><code>{view.profile.username}</code></dd>
            <dt>{t.id}</dt><dd><code>{view.profile.id}</code></dd>
            <dt>{t.source}</dt><dd>{t.sources[view.profile.identitySource]}</dd>
            <dt>{t.roles}</dt><dd>{view.profile.roles.length === 0 ? text.home.noRole : view.profile.roles.map((r) => <Badge key={r} tone="neutral">{r}</Badge>)}</dd>
          </dl>
          <h2>{t.secondFactor}</h2>
          <dl className={portalIdentityClass}>
            <dt>{t.totp}</dt><dd>{view.profile.mfa.totp ? <Badge tone="success">{t.configured}</Badge> : <Badge tone="neutral">{t.notConfigured}</Badge>}</dd>
            <dt>{t.keys}</dt><dd>{view.profile.mfa.securityKeys.length === 0 ? t.noKey : t.keyCount(view.profile.mfa.securityKeys.length)}</dd>
          </dl>
          {view.profile.mfa.totp || view.profile.mfa.securityKeys.length > 0 ? <MyDevices api={api} onSignOut={onSignOut} /> : null}
          {view.profile.mfa.totp || view.profile.mfa.securityKeys.length > 0 ? <MyRecoveryCodes api={api} onSignOut={onSignOut} /> : null}
          <p className={mutedTextClass}>{t.where}</p>
        </>
      ) : null}
    </section>
  );
}
