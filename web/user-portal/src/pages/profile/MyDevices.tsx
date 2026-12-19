import { FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, Form, Input, Label, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { type Device, loadDevices, maxDeviceName, renameDevice, revokeTrustedDevice } from "./devices";

// The holder's security keys and their names (ADR-0175): the one gesture the portal offers on a
// second factor is to name a key. A name is shown as text; one never given shows the key's rank.

type View = { phase: "loading" } | { phase: "ready"; devices: Device[] } | { phase: "expired" } | { phase: "unavailable" };

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

export function MyDevices({ api, onSignOut }: { api: Api; onSignOut: () => void }) {
  const [view, setView] = useState<View>({ phase: "loading" });
  const [editing, setEditing] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string | null>(null);
  const inFlight = useRef<AbortController | null>(null);
  const t = text.profile.devices;

  const load = useCallback(() => {
    inFlight.current?.abort();
    const ctl = new AbortController();
    inFlight.current = ctl;
    loadDevices(api, ctl.signal)
      .then((devices) => { if (!ctl.signal.aborted) setView(devices ? { phase: "ready", devices } : { phase: "unavailable" }); })
      .catch((err) => { if (!ctl.signal.aborted) setView(err instanceof ApiError && err.status === 401 ? { phase: "expired" } : { phase: "unavailable" }); });
  }, [api]);

  useEffect(() => {
    load();
    return () => inFlight.current?.abort();
  }, [load]);

  function edit(d: Device) {
    setEditing(d.id);
    setDraft(d.name);
    setRefusal(null);
  }

  async function save(e: FormEvent, id: string) {
    e.preventDefault();
    if (draft.trim() === "") return;
    setBusy(true);
    setRefusal(null);
    try {
      await renameDevice(api, id, draft);
      setEditing(null);
      load();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) setView({ phase: "expired" });
      else if (err instanceof ApiError && err.status === 404) {
        setEditing(null);
        setRefusal(t.gone);
        load();
      } else setRefusal(err instanceof ApiError && err.status === 400 ? t.badName : t.renameFailed);
    } finally {
      setBusy(false);
    }
  }

  async function revoke(id: string) {
    setBusy(true);
    setRefusal(null);
    try {
      await revokeTrustedDevice(api, id);
      setRefusal(null);
      load();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) setView({ phase: "expired" });
      else if (err instanceof ApiError && err.status === 404) { setRefusal(t.gone); load(); }
      else setRefusal(t.revokeFailed);
    } finally {
      setBusy(false);
    }
  }

  if (view.phase === "loading") return <p role="status">{t.loading}</p>;
  if (view.phase === "expired") {
    return <Alert tone="warning">{text.catalogue.expired}{" "}<Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert>;
  }
  if (view.phase === "unavailable") return <Alert tone="danger">{t.unavailable}</Alert>;
  if (view.devices.length === 0) return null;
  return (
    <>
      {refusal ? <Alert tone="danger">{refusal}</Alert> : null}
      <Table>
        <TableCaption>{t.caption}</TableCaption>
        <TableHeader><TableRow><TableHead>{t.name}</TableHead><TableHead>{text.profile.createdAt}</TableHead><TableHead>{text.profile.lastUsedAt}</TableHead><TableHead>{t.expiresAt}</TableHead><TableHead>{t.actions}</TableHead></TableRow></TableHeader>
        <TableBody>
          {view.devices.map((d, i) => (
            <TableRow key={d.id}>
              <TableCell>
                {editing === d.id ? (
                  <Form className="flex flex-wrap items-end gap-2" aria-label={t.renameAria(d.name || text.profile.keyN(i + 1))} onSubmit={(e) => save(e, d.id)}>
                    <Label>
                      {t.newName}
                      <Input name="deviceName" autoComplete="off" maxLength={maxDeviceName} value={draft} onChange={(e) => setDraft(e.target.value)} required />
                    </Label>
                    <Button type="submit" variant="primary" disabled={busy || draft.trim() === ""}>{t.save}</Button>
                    <Button type="button" variant="ghost" disabled={busy} onClick={() => setEditing(null)}>{t.cancel}</Button>
                  </Form>
                ) : (
                  <span className="inline-flex flex-wrap items-center gap-2">
                    {d.name || <span className={mutedTextClass}>{text.profile.keyN(i + 1)}</span>}
                    <Badge tone="neutral">{d.kind === "trusted-device" ? t.trustedDevice : d.kind === "passkey" ? t.passkey : t.securityKey}</Badge>
                    {d.kind === "passkey" && d.backedUp ? <Badge tone="success">{t.synchronized}</Badge> : d.kind === "passkey" && d.backupEligible ? <Badge tone="neutral">{t.synchronizable}</Badge> : null}
                  </span>
                )}
              </TableCell>
              <TableCell><time dateTime={d.createdAt}>{when().format(new Date(d.createdAt))}</time></TableCell>
              <TableCell>{d.lastUsedAt ? <time dateTime={d.lastUsedAt}>{when().format(new Date(d.lastUsedAt))}</time> : text.profile.neverUsed}</TableCell>
              <TableCell>{d.expiresAt ? <time dateTime={d.expiresAt}>{when().format(new Date(d.expiresAt))}</time> : "—"}</TableCell>
              <TableCell>
                {editing === d.id ? null : d.kind === "trusted-device" ? (
                  <Button type="button" variant="secondary" disabled={busy || editing !== null} onClick={() => revoke(d.id)} aria-label={t.revokeAria(d.name)}>{t.revoke}</Button>
                ) : (
                  <Button type="button" variant="secondary" disabled={busy || editing !== null} onClick={() => edit(d)} aria-label={t.renameAria(d.name || text.profile.keyN(i + 1))}>{t.rename}</Button>
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </>
  );
}
