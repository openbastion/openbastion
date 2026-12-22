import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { Alert, Badge, Button, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { MyRecoveryCodes } from "../profile/MyRecoveryCodes";
import { loadProfile, type Profile as ProfileData } from "../profile/profile";
import { portalCardClass, portalActionsClass, portalResourcesClass, portalSectionHeadClass } from "../../app/portal-classes";

// The caller's factors (ADR-0137, ADR-0183): what GET /me/profile says the server knows — the
// authenticator application, the security keys and their dates — and the recovery codes, the one
// gesture the portal offers on the second factor besides naming a key (ADR-0177). Enrollment and
// revocation are not portal gestures (ADR-0163 § 5): the page says where they happen, and never
// treats a frontend step as proof of authentication.

type View = { phase: "loading" } | { phase: "ready"; profile: ProfileData } | { phase: "expired" } | { phase: "unavailable" };

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

export function SecurityMfa({ api, me, onSignOut }: { api: Api; me: string; onSignOut: () => void }) {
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

  const t = text.securityMfa;
  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-mfa-title" aria-busy={view.phase === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-mfa-title">{t.title}</h1>
        <Button type="button" variant="secondary" onClick={() => navigate("/security")}>{t.back}</Button>
      </div>
      <p className={mutedTextClass}>{t.intro}</p>
      {view.phase === "loading" ? <p role="status">{text.security.loading}</p> : null}
      {view.phase === "expired" ? <Alert tone="warning">{text.catalogue.expired} <Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert> : null}
      {view.phase === "unavailable" ? <Alert tone="danger">{text.security.unavailable}</Alert> : null}
      {view.phase === "ready" ? (
        <>
          <h2>{t.totp}</h2>
          <p>{view.profile.mfa.totp ? <Badge tone="success">{text.profile.configured}</Badge> : <Badge tone="neutral">{text.profile.notConfigured}</Badge>}</p>
          <h2>{t.keys}</h2>
          {view.profile.mfa.securityKeys.length === 0 ? <p>{t.noKey}</p> : (
            <Table>
              <TableCaption>{t.keysCaption}</TableCaption>
              <TableHeader><TableRow><TableHead>{text.profile.keyN(1)}</TableHead><TableHead>{t.keyAdded}</TableHead><TableHead>{t.keyLastUsed}</TableHead></TableRow></TableHeader>
              <TableBody>
                {view.profile.mfa.securityKeys.map((key, i) => (
                  <TableRow key={`${key.createdAt}-${i}`}>
                    <TableCell>{text.profile.keyN(i + 1)}</TableCell>
                    <TableCell><time dateTime={key.createdAt}>{when().format(new Date(key.createdAt))}</time></TableCell>
                    <TableCell>{key.lastUsedAt ? <time dateTime={key.lastUsedAt}>{when().format(new Date(key.lastUsedAt))}</time> : t.neverUsed}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          {/* Codes without a second factor prove nothing: the section appears with a factor, as it
              did on the profile before the security screens existed (ADR-0177). */}
          {view.profile.mfa.totp || view.profile.mfa.securityKeys.length > 0 ? <MyRecoveryCodes api={api} onSignOut={onSignOut} /> : null}
          <p className={mutedTextClass}>{t.stepUp}</p>
          <p className={mutedTextClass}>{text.profile.where}</p>
          <div className={portalActionsClass}>
            <Button type="button" variant="secondary" onClick={() => navigate("/security/devices")}>{text.security.manageDevices}</Button>
          </div>
        </>
      ) : null}
    </section>
  );
}
