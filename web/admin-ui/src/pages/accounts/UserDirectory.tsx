import { FormEvent, useEffect, useRef, useState } from "react";
import { Alert, Button, Form, Input, Label, Select, cn, dataTableClass, emptyStateClass, hintClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import type { Credentials } from "@openbastion/auth-ui";
import { useCapabilities } from "../../shared/capabilities";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { GatedButton } from "../../shared/ui/GatedButton";
import { ReferencePager } from "../../shared/ui/ReferencePager";
import { referenceCellNoteClass, referenceIdentifierClass, referencePanelClass, referenceTableClass, referenceTableToolbarClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";
import { toolbarDateClass } from "../sessions/sessions-classes";
import { UserSource, UserStateBadge } from "./UserLabels";
import { UserPanel, type PanelTarget } from "./UserPanel";
import { refusalText, userStates, validUserPage, type UserPage, type UserState } from "./userAccounts";

interface Filters { text: string; state: "" | UserState }

// The people who sign in to OpenBastion (ADR-0229), not the accounts of the targets. The server
// writes each page read to the audit: one is asked for when the tab opens, then only on demand.
export function UserDirectory({ credentials }: { credentials?: Credentials } = {}) {
  const { api } = useSignedIn();
  const { t } = useAppTranslation();
  const { status, visible } = useCapabilities();
  const [form, setForm] = useState<Filters>({ text: "", state: "" });
  // applied: the filters of the page shown, which paging keeps while the form is being edited.
  const [applied, setApplied] = useState<Filters>(form);
  const [result, setResult] = useState<UserPage>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const [target, setTarget] = useState<PanelTarget>();
  const latest = useRef(0);
  const allowed = status !== "loading" && visible("users.read");

  async function read(filters: Filters, page: number) {
    const request = ++latest.current;
    setLoading(true);
    setError(undefined);
    try {
      const query = new URLSearchParams({ page: String(page) });
      if (filters.text) query.set("q", filters.text);
      if (filters.state) query.set("state", filters.state);
      const response = await api.request<unknown>("GET", `/directory/users/search?${query.toString()}`);
      if (request !== latest.current) return;
      if (!validUserPage(response, page)) throw new Error("not a page of accounts");
      setApplied(filters);
      setResult(response);
    } catch (err) {
      if (request !== latest.current) return;
      setResult(undefined);
      setError(refusalText(err, t));
    } finally {
      if (request === latest.current) setLoading(false);
    }
  }

  useEffect(() => {
    if (allowed) void read(form, 1);
    return () => { latest.current += 1; };
    // One read when the tab opens for those whose policies allow it; the form decides the others.
  }, [allowed, api]);

  function submit(event: FormEvent) {
    event.preventDefault();
    const filters = { ...form, text: form.text.trim() };
    setForm(filters);
    void read(filters, 1);
  }

  function close(changed: boolean) {
    setTarget(undefined);
    if (changed) void read(applied, result?.page ?? 1);
  }

  if (!allowed) return <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("common.loading")}</p>;

  return (
    <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("users.title")}>
      <Form className={referenceTableToolbarClass} onSubmit={submit} aria-label={t("users.filters.aria")}>
        <Label className={toolbarDateClass}><span>{t("users.filters.text")}</span><Input type="search" maxLength={128} value={form.text} onChange={(event) => { const { value } = event.target; setForm((f) => ({ ...f, text: value })); }} /></Label>
        <Label className={toolbarDateClass}>
          <span>{t("users.filters.state")}</span>
          <Select value={form.state} onChange={(event) => { const { value } = event.target; setForm((f) => ({ ...f, state: value as Filters["state"] })); }}>
            <option value="">{t("users.filters.anyState")}</option>
            {userStates.map((state) => <option key={state} value={state}>{t(`users.states.${state}`)}</option>)}
          </Select>
        </Label>
        <Button type="submit" disabled={loading}>{t("users.filters.submit")}</Button>
        <GatedButton capability="users.create" type="button" variant="primary" className="ms-auto" onClick={() => setTarget({ gesture: "create" })}>{t("users.create.open")}</GatedButton>
      </Form>
      {loading && !result ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("common.loading")}</p> : null}
      {error ? <Alert tone="danger" className="[margin:0_var(--ob-reference-card-padding-x)_1rem]">{error}</Alert> : null}
      {result && result.items.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("users.empty")}</p> : null}
      {result && result.items.length > 0 ? (
        <div className={cn(tableWrapClass, referenceTableWrapClass)} aria-busy={loading}>
          <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass)}>
            <caption className={visuallyHiddenClass}>{t("users.title")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("users.columns.user")}</th>
                <th scope="col">{t("users.columns.source")}</th>
                <th scope="col">{t("users.columns.roles")}</th>
                <th scope="col">{t("users.columns.state")}</th>
                <th scope="col"><span className={visuallyHiddenClass}>{t("users.columns.actions")}</span></th>
              </tr>
            </thead>
            <tbody>
              {result.items.map((user) => (
                <tr key={user.id}>
                  <td><span className={referenceIdentifierClass}>{user.username}</span><span className={referenceCellNoteClass}>{user.displayName}</span></td>
                  <td><UserSource user={user} /></td>
                  <td>{user.roles.length > 0 ? user.roles.join(", ") : t("users.noRole")}</td>
                  <td><UserStateBadge state={user.state} /></td>
                  <td><Button variant="ghost" aria-label={t("users.manageUser", { username: user.username })} onClick={() => setTarget({ userId: user.id })}>{t("users.manage")}</Button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {result && result.totalItems > 0 ? (
        <ReferencePager page={result.page} pageSize={result.pageSize} totalItems={result.totalItems} noun={t("users.noun")} onPage={(page) => void read(applied, page)} />
      ) : null}
      <p data-slot="hint" className={cn(hintClass, "[padding:0_var(--ob-reference-card-padding-x)_1rem]")}>{t("users.recorded")}</p>
      {target ? <UserPanel target={target} credentials={credentials} onClose={close} /> : null}
    </section>
  );
}
