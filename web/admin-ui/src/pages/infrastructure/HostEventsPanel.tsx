import { FormEvent, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, Form, Input, Label, Select, cn, dataTableClass, emptyStateClass, hintClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { ApiError, HostEvent, HostEventPage } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { referenceAddressClass, referenceCellNoteClass, referenceIdentifierClass, referencePanelClass, referencePillClass, referenceTableClass, referenceTableToolbarClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";
import { toolbarDateClass } from "../sessions/sessions-classes";

const kinds = ["ssh.login", "ssh.login_failed", "remote.login", "remote.login_failed", "sudo.command", "account.added", "account.changed", "account.renamed", "account.enabled", "account.disabled", "account.password_reset", "account.removed", "group.joined", "group.left", "ssh_key.added", "ssh_key.removed", "file.changed", "watch.started", "watch.stopped", "collection.started", "collection.lost", "collection.unparsed", "collection.unverified"];
const origins = ["outside", "bastion", "session", "pending"] as const;
const originTones = { session: "success", bastion: "info", outside: "danger", pending: "warning" } as const;
const claimRefusals = ["unknown_session", "not_open", "account_gone", "other_host", "other_account"];
const lossReasons = ["journal_erased", "position_lost", "centre_went_back", "journal_rate_limit", "reader_stopped"];
const watches = ["accounts", "files", "keys", "logins"];
const methods = ["rdp", "network"];
const fileStates = ["created", "changed", "removed"];
// The label around it draws the frame.
const filterSelectClass = "[border:0] [min-height:0] h-full bg-transparent";
const pageSize = 50;
const dayMs = 24 * 60 * 60 * 1000;

interface Filters { host: string; origin: string; kind: string; account: string; address: string; days: string }

// What the Security Agents saw on the hosts (ADR-0251). Each page read is on the audit trail under the
// reader's name: one is read when the tab opens, and no other until they act.
export function HostEventsPanel({ now = () => Date.now() }: { now?: () => number } = {}) {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  const [form, setForm] = useState<Filters>({ host: "", origin: "", kind: "", account: "", address: "", days: "1" });
  const [events, setEvents] = useState<HostEvent[]>();
  // The filters of the page shown, period included, which the next one keeps while the form is edited.
  const [applied, setApplied] = useState<{ query: Record<string, string>; cursor: string }>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<unknown>();
  const latest = useRef(0);

  async function read(query: Record<string, string>, cursor = "") {
    const request = ++latest.current;
    setLoading(true);
    setError(undefined);
    if (!cursor) { setEvents(undefined); setApplied(undefined); }
    try {
      const page = await api.request<HostEventPage>("GET", `/host-events?${new URLSearchParams({ ...query, ...(cursor ? { cursor } : {}) }).toString()}`);
      if (request !== latest.current) return;
      setEvents((before) => (cursor ? [...(before ?? []), ...page.items] : page.items));
      setApplied({ query, cursor: page.nextCursor });
    } catch (err) {
      if (request === latest.current) setError(err);
    } finally {
      if (request === latest.current) setLoading(false);
    }
  }

  function search() {
    const { days, ...rest } = form;
    const to = now();
    const query: Record<string, string> = { from: new Date(to - Number(days) * dayMs).toISOString(), to: new Date(to).toISOString(), limit: String(pageSize) };
    for (const [name, value] of Object.entries(rest)) if (value.trim()) query[name] = value.trim();
    void read(query);
  }

  useEffect(() => {
    search();
    return () => { latest.current += 1; };
  }, [api]);

  const field = (name: keyof Filters) => ({
    value: form[name],
    onChange: (event: { target: { value: string } }) => { const { value } = event.target; setForm((f) => ({ ...f, [name]: value })); },
  });
  const status = error instanceof ApiError ? error.status : undefined;
  if (status === 501) {
    return <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("infrastructure.tabs.hostEvents")}><p data-slot="empty-state" className={emptyStateClass}>{t("hosts.off")}</p></section>;
  }
  const date = (value: string) => new Date(value).toLocaleString(i18n.language);
  return (
    <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("infrastructure.tabs.hostEvents")}>
      <Form className={referenceTableToolbarClass} aria-label={t("hostEvents.filters.aria")} onSubmit={(event: FormEvent) => { event.preventDefault(); search(); }}>
        <Label className={toolbarDateClass}><span>{t("hostEvents.filters.host")}</span><Input maxLength={63} autoComplete="off" spellCheck={false} {...field("host")} /></Label>
        <Label className={toolbarDateClass}><span>{t("hostEvents.filters.origin")}</span>
          <Select className={filterSelectClass} {...field("origin")}><option value="">{t("hostEvents.anyOrigin")}</option>{origins.map((o) => <option key={o} value={o}>{t(`hostEvents.origins.${o}`)}</option>)}</Select></Label>
        <Label className={toolbarDateClass}><span>{t("hostEvents.filters.kind")}</span>
          <Select className={filterSelectClass} {...field("kind")}><option value="">{t("hostEvents.any")}</option>{kinds.map((k) => <option key={k} value={k}>{t(`hostEvents.kinds.${k.replace(".", "_")}`)}</option>)}</Select></Label>
        <Label className={toolbarDateClass}><span>{t("hostEvents.filters.account")}</span><Input maxLength={256} autoComplete="off" spellCheck={false} {...field("account")} /></Label>
        <Label className={toolbarDateClass}><span>{t("hostEvents.filters.address")}</span><Input maxLength={45} autoComplete="off" spellCheck={false} {...field("address")} /></Label>
        <Label className={toolbarDateClass}><span>{t("hostEvents.filters.period")}</span>
          <Select className={filterSelectClass} {...field("days")}>{["1", "7", "30"].map((d) => <option key={d} value={d}>{t(`hostEvents.periods.${d}`)}</option>)}</Select></Label>
        <Button type="submit" variant="primary" disabled={loading}>{t("hostEvents.filters.submit")}</Button>
      </Form>
      {loading && !events ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("common.loading")}</p> : null}
      {error ? <Alert tone="danger">{status === 403 && !form.host.trim() ? t("hostEvents.forbidden") : error instanceof ApiError ? `${error.status} — ${error.message}` : String((error as Error)?.message ?? error)}</Alert> : null}
      {events?.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("hostEvents.empty")}</p> : null}
      {events && events.length > 0 ? (
        <div className={cn(tableWrapClass, referenceTableWrapClass)} aria-busy={loading}>
          <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass)}>
            <caption className={visuallyHiddenClass}>{t("hostEvents.tableCaption")}</caption>
            <thead>
              <tr>{(["at", "host", "event", "account", "address", "origin"] as const).map((c) => <th key={c} scope="col">{t(`hostEvents.columns.${c}`)}</th>)}</tr>
            </thead>
            <tbody>{events.map((e) => <EventRow key={e.id} event={e} date={date} />)}</tbody>
          </table>
        </div>
      ) : null}
      {applied?.cursor ? <div className="[padding:0.75rem_var(--ob-reference-card-padding-x)]"><Button type="button" disabled={loading} onClick={() => void read(applied.query, applied.cursor)}>{t("hostEvents.more")}</Button></div> : null}
      <p data-slot="hint" className={cn(hintClass, "[padding:0.75rem_var(--ob-reference-card-padding-x)_1rem]")}>{t("hostEvents.hint")}</p>
    </section>
  );
}

function EventRow({ event: e, date }: { event: HostEvent; date: (value: string) => string }) {
  const { t } = useAppTranslation();
  const kind = kinds.includes(e.kind) ? t(`hostEvents.kinds.${e.kind.replace(".", "_")}`) : t("hostEvents.kinds.other", { kind: e.kind });
  const notes = [
    e.method && methods.includes(e.method) ? t(`hostEvents.methods.${e.method}`) : e.method,
    e.program,
    e.target && e.kind === "sudo.command" ? t("hostEvents.asTarget", { target: e.target }) : undefined,
    e.target && e.kind === "account.renamed" ? t("hostEvents.formerly", { name: e.target }) : undefined,
    e.target && e.kind.startsWith("group.") ? t("hostEvents.group", { group: e.target }) : undefined,
    e.uid === 0 ? t("hostEvents.allRights") : e.uid !== undefined ? t("hostEvents.uid", { uid: e.uid }) : undefined,
    e.kind.startsWith("ssh_key.") ? e.key : undefined,
    e.watch ? t(`hostEvents.watches.${watches.includes(e.watch) ? e.watch : "other"}`, { watch: e.watch }) : undefined,
    e.file ? `${e.file.path} (${t(`hostEvents.fileStates.${fileStates.includes(e.file.state) ? e.file.state : "other"}`, { state: e.file.state })})` : undefined,
    e.file?.owner ? t("hostEvents.fileOwner", { owner: e.file.owner, mode: e.file.mode }) : undefined,
    e.refused ? t("hostEvents.refused") : undefined,
    e.reason ? t(`hostEvents.reasons.${lossReasons.includes(e.reason) ? e.reason : "other"}`, { reason: e.reason }) : undefined,
    e.count ? t("hostEvents.times", { count: e.count }) : undefined,
    e.until ? t("hostEvents.until", { date: date(e.until) }) : undefined,
  ].filter(Boolean);
  return (
    <tr>
      <td><time dateTime={e.at}>{date(e.at)}</time></td>
      <td><span className={cn(referenceIdentifierClass, "whitespace-nowrap")}>{e.host}</span></td>
      <td>{kind}{notes.length > 0 ? <span className={referenceCellNoteClass}>{notes.join(" · ")}</span> : null}</td>
      <td>{e.account ? <code>{e.account}</code> : e.kind.endsWith(".login_failed") ? <em>{t("hostEvents.unknownAccount")}</em> : "—"}</td>
      <td>{e.address ? <code className={referenceAddressClass}>{e.address}</code> : "—"}</td>
      <td>{e.origin ? <Origin event={e} /> : "—"}</td>
    </tr>
  );
}

function Origin({ event: e }: { event: HostEvent }) {
  const { t } = useAppTranslation();
  if (!e.origin) return null;
  const why = t(`hostEvents.claimRefused.${claimRefusals.includes(e.claimRefused ?? "") ? e.claimRefused : "other"}`, { why: e.claimRefused });
  return (
    <>
      <Badge className={referencePillClass} tone={originTones[e.origin] ?? "neutral"}>{t(`hostEvents.origins.${e.origin}`)}</Badge>
      {e.origin === "bastion" || e.claimedSession ? <span className={referenceCellNoteClass}>{t(`hostEvents.originNotes.${e.origin}`, { session: e.claimedSession, why })}</span> : null}
    </>
  );
}
