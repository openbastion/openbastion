import { useEffect, useState } from "react";
import { Alert, Button } from "@openbastion/ui";
import { useCapabilities } from "../../shared/capabilities";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { ReferenceCard, ReferenceFact, ReferenceFacts, ReferenceRow, ReferenceState } from "../../shared/ui/ReferenceCard";
import { readScimProviders, scimState, secretEndsSoon, type ScimProvider } from "./scimStatus";

const tones = { held: "accent", noSecret: "accent", silent: "accent", never: "quiet", receiving: "success" } as const;

// Whether each provider still announces its departures (ADR-0244). Nothing is changed here: the
// secret and the guard are those of openbastion-cli.
export function ScimProviders() {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const { status, can } = useCapabilities();
  const allowed = can("users.read");
  const [providers, setProviders] = useState<ScimProvider[]>();
  const [failed, setFailed] = useState(false);
  const [reads, setReads] = useState(0);

  useEffect(() => {
    if (!allowed) return;
    let current = true;
    setProviders(undefined);
    setFailed(false);
    api.request<unknown>("GET", "/directory/scim")
      .then((answer) => {
        const read = readScimProviders(answer);
        if (!read) throw new Error("not the state of SCIM");
        if (current) setProviders(read);
      })
      .catch(() => { if (current) setFailed(true); });
    return () => { current = false; };
  }, [api, allowed, reads]);

  return (
    <ReferenceCard title={t("settings.identities.scim.title")} subtitle={t("settings.identities.scim.subtitle")} footer={t("settings.identities.scim.note")}>
      {!allowed && status !== "loading" ? <p className="m-0">{t("settings.identities.scim.forbidden")}</p> : null}
      {failed ? (
        <Alert tone="danger">{t("settings.identities.scim.unavailable")} <Button onClick={() => setReads((n) => n + 1)}>{t("common.actions.retry")}</Button></Alert>
      ) : null}
      {(allowed && !providers && !failed) || status === "loading" ? <p role="status" className="m-0">{t("common.loading")}</p> : null}
      {providers?.length === 0 ? <p className="m-0">{t("settings.identities.scim.none")}</p> : null}
      {providers?.map((p) => <Provider key={p.id} provider={p} />)}
    </ReferenceCard>
  );
}

function Provider({ provider: p }: { provider: ScimProvider }) {
  const { t, i18n } = useAppTranslation();
  const at = (time: string) => new Intl.DateTimeFormat(i18n.language, { dateStyle: "medium", timeStyle: "short" }).format(new Date(time));
  const when = (time?: string) => (time ? <time dateTime={time}>{at(time)}</time> : undefined);
  const state = scimState(p);
  return (
    <div role="group" aria-label={p.label || p.id} className="grid gap-3">
      <ReferenceRow title={p.label || p.id} description={<>{p.source.toUpperCase()} · <code>{p.id}</code></>}
        badge={<ReferenceState tone={tones[state]}>{t(`settings.identities.scim.states.${state}`)}</ReferenceState>} />
      {p.heldSince ? <Alert tone="warning"><div className="grid gap-2"><p className="m-0">{t("settings.identities.scim.held", { since: at(p.heldSince) })}</p><code>openbastion-cli scim confirm-departures -provider {p.id}</code></div></Alert> : null}
      {!p.secretExpiresAt ? <Alert tone="warning">{t("settings.identities.scim.noSecret")}</Alert> : null}
      {state === "silent" ? <Alert tone="warning">{t(`settings.identities.scim.silent.${p.silentReason === "secret_refused" ? "secretRefused" : "noRequest"}`)}</Alert> : null}
      {secretEndsSoon(p, Date.now()) ? <Alert tone="warning">{t("settings.identities.scim.secretSoon", { until: at(p.secretExpiresAt!) })}</Alert> : null}
      <ReferenceFacts>
        <ReferenceFact label={t("settings.identities.scim.lastRequest")} value={when(p.lastRequestAt) ?? t("settings.identities.scim.neverCalled")} />
        <ReferenceFact label={t("settings.identities.scim.active")} value={p.activePersons} />
        <ReferenceFact label={t("settings.identities.scim.inactive")} value={p.inactivePersons} />
        <ReferenceFact label={t("settings.identities.scim.groups")} value={p.groups} />
        <ReferenceFact label={t("settings.identities.scim.secretUntil")} value={when(p.secretExpiresAt) ?? "—"} />
        <ReferenceFact label={t("settings.identities.scim.others")} value={t(p.requireProvisioned ? "settings.identities.scim.othersRefused" : "settings.identities.scim.othersAllowed")} />
        {p.confirmedUntil ? <ReferenceFact label={t("settings.identities.scim.confirmedUntil")} value={when(p.confirmedUntil)} /> : null}
      </ReferenceFacts>
    </div>
  );
}
