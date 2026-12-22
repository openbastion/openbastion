import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { Alert, Badge, Button, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { loadProfile, type Profile as ProfileData } from "../profile/profile";
import { portalCardClass, portalActionsClass, portalIdentityClass, portalResourcesClass, portalSectionHeadClass } from "../../app/portal-classes";

// The portal's security, at its own address (ADR-0137, ADR-0183): the state of the caller's second
// factor as the server knows it (GET /me/profile), and the two places where the gestures the API
// allows are made. The page enrolls and revokes nothing itself (ADR-0163 § 5): an enrollment needs
// an administrator's code, a key's revocation the admin CLI. A frontend step is never proof of
// authentication.

type View = { phase: "loading" } | { phase: "ready"; profile: ProfileData } | { phase: "expired" } | { phase: "unavailable" };

export function Security({ api, me, onSignOut }: { api: Api; me: string; onSignOut: () => void }) {
  const navigate = useNavigate();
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

  const t = text.security;
  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-security-title" aria-busy={view.phase === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-security-title">{t.title}</h1>
        <Button type="button" variant="secondary" disabled={view.phase === "loading"} onClick={load}>{text.resources.reload}</Button>
      </div>
      <p className={mutedTextClass}>{t.intro}</p>
      {view.phase === "loading" ? <p role="status">{t.loading}</p> : null}
      {view.phase === "expired" ? <Alert tone="warning">{text.catalogue.expired} <Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert> : null}
      {view.phase === "unavailable" ? <Alert tone="danger">{t.unavailable}</Alert> : null}
      {view.phase === "ready" ? (
        <>
          <h2>{t.factors}</h2>
          <dl className={portalIdentityClass}>
            <dt>{text.profile.totp}</dt><dd>{view.profile.mfa.totp ? <Badge tone="success">{text.profile.configured}</Badge> : <Badge tone="neutral">{text.profile.notConfigured}</Badge>}</dd>
            <dt>{text.profile.keys}</dt><dd>{view.profile.mfa.securityKeys.length === 0 ? text.profile.noKey : text.profile.keyCount(view.profile.mfa.securityKeys.length)}</dd>
          </dl>
          <p className={mutedTextClass}>{t.factorsHelp}</p>
          <div className={portalActionsClass}>
            <Button type="button" variant="secondary" onClick={() => navigate("/security/mfa")}>{t.manageFactors}</Button>
            <Button type="button" variant="secondary" onClick={() => navigate("/security/devices")}>{t.manageDevices}</Button>
          </div>
          <p className={mutedTextClass}>{t.preferences}</p>
        </>
      ) : null}
    </section>
  );
}
