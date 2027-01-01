import { useEffect, useRef, useState } from "react";
import { AppConfirmDialog, Badge, Checkbox, FormField, Input, Label, Select, Textarea, cn, dataTableClass, emptyStateClass, hintClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { ApiError, MonitoredHost, MonitoredHostEnrollment, RemoteSite } from "../../shared/api";
import { Notice } from "../../shared/Notice";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { Button } from "../../shared/ui/Button";
import { FormCard } from "../../shared/ui/FormCard";
import { GatedButton } from "../../shared/ui/GatedButton";
import { Modal } from "../../shared/ui/Modal";
import { referenceAddressClass, referenceCellNoteClass, referenceIdentifierClass, referencePanelClass, referencePillClass, referenceTableClass, referenceTableToolbarClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";
import { EnrollmentText, namePattern, useSending } from "./SitesPanel";

const tones = { reporting: "success", silent: "danger", pending: "warning", revoked: "neutral" } as const;
const lateAfterSeconds = 120; // a sign of life is a minute apart

const hostPath = (h: MonitoredHost, action: "enrollment" | "revocation") => `/hosts/${encodeURIComponent(h.name)}/${action}`;

// The hosts whose Security Agent says who enters them (ADR-0251). What it says is in HostEventsPanel: who
// administers the agents may have no right to read it.
export function HostsPanel() {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  const [hosts, setHosts] = useState<MonitoredHost[]>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>();
  const [ok, setOk] = useState<string>();
  const [refused, setRefused] = useState<unknown>();
  const [withRevoked, setWithRevoked] = useState(false);
  const [declaring, setDeclaring] = useState(false);
  const [enrollment, setEnrollment] = useState<MonitoredHostEnrollment>();
  const [revoking, setRevoking] = useState<MonitoredHost>();
  const latest = useRef(0);

  function read() {
    const request = ++latest.current;
    setLoading(true);
    api.request<{ items: MonitoredHost[] }>("GET", "/hosts")
      .then((result) => { if (request === latest.current) { setHosts(result.items); setError(undefined); } })
      .catch((err: unknown) => { if (request === latest.current) { setHosts(undefined); setError(err); } })
      .finally(() => { if (request === latest.current) setLoading(false); });
  }
  useEffect(() => {
    read();
    return () => { latest.current += 1; };
  }, [api]);

  function start(action: () => void) {
    setOk(undefined);
    setRefused(undefined);
    action();
  }

  async function newToken(h: MonitoredHost) {
    try {
      setEnrollment(await api.request<MonitoredHostEnrollment>("POST", hostPath(h, "enrollment")));
    } catch (err) {
      setRefused(err);
      read();
    }
  }

  async function revoke(h: MonitoredHost): Promise<boolean> {
    try {
      await api.request("POST", hostPath(h, "revocation"));
      setOk(t("hosts.revoked", { host: h.name }));
      return true;
    } catch (err) {
      setRefused(err);
      return false;
    } finally {
      setRevoking(undefined);
      read();
    }
  }

  if (error instanceof ApiError && error.status === 501) {
    return <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("infrastructure.tabs.hosts")}><p data-slot="empty-state" className={emptyStateClass}>{t("hosts.off")}</p></section>;
  }
  const date = (value: string) => new Date(value).toLocaleString(i18n.language);
  const shown = (hosts ?? []).filter((h) => withRevoked || h.status !== "revoked");
  return (
    <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("infrastructure.tabs.hosts")}>
      <div className={referenceTableToolbarClass}>
        <Label className="check">
          <Checkbox checked={withRevoked} onChange={(event) => setWithRevoked(event.target.checked)} />
          {t("hosts.withRevoked")}
        </Label>
        <Button type="button" className="ms-auto" disabled={loading} onClick={() => start(read)}>{t("hosts.refresh")}</Button>
        <GatedButton capability="hosts.manage" variant="primary" onClick={() => start(() => setDeclaring(true))}>{t("hosts.declare")}</GatedButton>
      </div>
      <div className="[margin:0_var(--ob-reference-card-padding-x)_1rem] empty:hidden"><Notice error={refused ?? error} ok={ok} /></div>
      {loading && !hosts ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("common.loading")}</p> : null}
      {hosts && shown.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("hosts.empty")}</p> : null}
      {shown.length > 0 ? (
        <div className={cn(tableWrapClass, referenceTableWrapClass)} aria-busy={loading}>
          <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass)}>
            <caption className={visuallyHiddenClass}>{t("hosts.tableCaption")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("hosts.columns.host")}</th>
                <th scope="col">{t("hosts.columns.addresses")}</th>
                <th scope="col">{t("hosts.columns.state")}</th>
                <th scope="col">{t("hosts.columns.seen")}</th>
                <th scope="col">{t("hosts.columns.agent")}</th>
                <th scope="col"><span className={visuallyHiddenClass}>{t("hosts.columns.actions")}</span></th>
              </tr>
            </thead>
            <tbody>
              {shown.map((h) => (
                <tr key={h.id}>
                  <td>
                    <span className={cn(referenceIdentifierClass, "whitespace-nowrap")}>{h.name}</span>
                    {h.site ? <span className={referenceCellNoteClass}>{t("sites.ofAccount", { site: h.site })}</span> : null}
                  </td>
                  <td>{h.addresses.map((a) => <code key={a} className={cn(referenceAddressClass, "block")}>{a}</code>)}</td>
                  <td>
                    <Badge className={referencePillClass} tone={tones[h.status]}>{t(`hosts.states.${h.status}`)}</Badge>
                    {h.revokedAt ? <span className={referenceCellNoteClass}>{t("hosts.revokedBy", { who: h.revokedBy, date: date(h.revokedAt) })}</span> : null}
                  </td>
                  <td>
                    {h.lastSeenAt ? date(h.lastSeenAt) : "—"}
                    {h.status === "reporting" && h.behindSeconds > lateAfterSeconds ? <span className={referenceCellNoteClass}>{t("hosts.behind", { minutes: Math.round(h.behindSeconds / 60) })}</span> : null}
                  </td>
                  <td>{h.agentVersion ? <>{[h.agentVersion, h.agentArch].filter(Boolean).join(" · ")}<span className={referenceCellNoteClass}>{t("sites.saidByAgent")}</span></> : "—"}</td>
                  <td>
                    {h.status === "pending" ? <GatedButton capability="hosts.manage" aria-label={t("hosts.tokenFor", { host: h.name })} onClick={() => start(() => void newToken(h))}>{t("hosts.token")}</GatedButton> : null}
                    {h.status !== "revoked" ? <GatedButton capability="hosts.manage" variant="ghost" aria-label={t("hosts.revokeOne", { host: h.name })} onClick={() => start(() => setRevoking(h))}>{t("hosts.revoke")}</GatedButton> : null}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      <p data-slot="hint" className={cn(hintClass, "[padding:0.75rem_var(--ob-reference-card-padding-x)_1rem]")}>{t("hosts.hint")}</p>

      {declaring ? (
        <Modal open onOpenChange={(open) => { if (!open) setDeclaring(false); }} title={t("hosts.declare")} description={t("hosts.declareDescription")}>
          <DeclareHost onDone={(given) => { setDeclaring(false); setEnrollment(given); read(); }} />
        </Modal>
      ) : null}
      {enrollment ? (
        <Modal open onOpenChange={(open) => { if (!open) { setEnrollment(undefined); read(); } }} title={t("hosts.enroll.title", { host: enrollment.host.name })} description={t("hosts.enroll.description", { time: new Date(enrollment.enrollment.expiresAt).toLocaleTimeString(i18n.language) })}>
          <EnrollmentText enrollment={enrollment.enrollment}>
            <li>{t("hosts.enroll.install")}</li>
            <li>{t("hosts.enroll.run")} <code>sudo -u openbastion-security-agent openbastion-security-agent enroll</code></li>
            <li>{t("hosts.enroll.paste")}</li>
            <li>{t("hosts.enroll.start")} <code>sudo systemctl start openbastion-security-agent</code></li>
          </EnrollmentText>
        </Modal>
      ) : null}
      {revoking ? (
        <AppConfirmDialog
          cancelLabel={t("common.actions.cancel")}
          workingLabel={t("common.actions.working")}
          title={t("hosts.revokeOne", { host: revoking.name })}
          description={t("hosts.revokeDescription")}
          confirmLabel={t("hosts.revoke")}
          onCancel={() => setRevoking(undefined)}
          onConfirm={() => revoke(revoking)}
        />
      ) : null}
    </section>
  );
}

function DeclareHost({ onDone }: { onDone: (given: MonitoredHostEnrollment) => void }) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const [name, setName] = useState("");
  const [addresses, setAddresses] = useState("");
  const [site, setSite] = useState("");
  // Without sites, or without the right to read them, the field does not show: a host has none by default.
  const [sites, setSites] = useState<string[]>([]);
  useEffect(() => {
    let current = true;
    api.request<{ items: RemoteSite[] }>("GET", "/sites")
      .then((result) => { if (current) setSites(result.items.map((s) => s.name)); })
      .catch(() => undefined);
    return () => { current = false; };
  }, [api]);
  const { sending, error, submit } = useSending(async () => {
    onDone(await api.request<MonitoredHostEnrollment>("POST", "/hosts", { name, addresses: addresses.split(/[\s,]+/).filter(Boolean), ...(site ? { site } : {}) }));
  });
  return (
    <FormCard label={t("hosts.declare")} submitLabel={t("hosts.declare")} submitting={sending} onSubmit={submit} error={error}>
      <FormField id="host-name" label={t("sites.name")} description={t("sites.nameHint")} required>
        <Input value={name} onChange={(e) => setName(e.target.value)} pattern={namePattern} maxLength={63} autoComplete="off" spellCheck={false} />
      </FormField>
      <FormField id="host-addresses" label={t("hosts.addresses")} description={t("hosts.addressesHint")} required>
        <Textarea value={addresses} onChange={(e) => setAddresses(e.target.value)} rows={3} spellCheck={false} />
      </FormField>
      {sites.length > 0 ? (
        <FormField id="host-site" label={t("hosts.site")} description={t("hosts.siteHint")}>
          <Select value={site} onChange={(e) => setSite(e.target.value)}>
            <option value="">{t("hosts.siteNone")}</option>
            {sites.map((s) => <option key={s} value={s}>{s}</option>)}
          </Select>
        </FormField>
      ) : null}
    </FormCard>
  );
}
