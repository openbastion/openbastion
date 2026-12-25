import { FormEvent, useEffect, useRef, useState } from "react";
import { Alert, Button, Form, Input, Label, Select, cn, emptyStateClass, hintClass, surfaceClass } from "@openbastion/ui";
import { useAppTranslation } from "../../shared/i18n";
import { Notice } from "../../shared/Notice";
import { useSignedIn } from "../../shared/session";
import { GatedButton } from "../../shared/ui/GatedButton";
import { ReferencePager } from "../../shared/ui/ReferencePager";
import { referencePanelClass, referencePanelHeadingClass, referenceTableToolbarClass } from "../../shared/ui/reference-classes";
import { toolbarDateClass } from "../sessions/sessions-classes";
import { PolicyTable } from "./PolicyTable";
import { PolicyWithdrawal } from "./PolicyWithdrawal";
import { validPolicyPage, type Policy, type PolicyPage } from "./policyData";

interface Filters { role: string; effect: string }

// The policies as the server pages them. Each page read is written to the audit: one is asked for
// when the tab opens and after a creation (`created` counts them) or a withdrawal, then only on demand.
export function PolicyList({ created }: { created: number }) {
  const { api } = useSignedIn();
  const { t } = useAppTranslation();
  const [form, setForm] = useState<Filters>({ role: "", effect: "" });
  // applied: the filters of the page shown, which paging keeps while the form is being edited.
  const [applied, setApplied] = useState<Filters>(form);
  const [result, setResult] = useState<PolicyPage>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<unknown>();
  const [leaving, setLeaving] = useState<Policy>(); // the policy whose withdrawal is asked for
  const [withdrawn, setWithdrawn] = useState<string>();
  const latest = useRef(0);

  async function read(filters: Filters, page: number) {
    const request = ++latest.current;
    setLoading(true);
    setError(undefined);
    try {
      const query = new URLSearchParams({ page: String(page) });
      if (filters.role) query.set("role", filters.role);
      if (filters.effect) query.set("effect", filters.effect);
      const response = await api.request<unknown>("GET", `/policies?${query.toString()}`);
      if (request !== latest.current) return;
      if (!validPolicyPage(response, page)) throw new Error(t("policies.unreadable"));
      setApplied(filters);
      setResult(response);
    } catch (err) {
      if (request !== latest.current) return;
      setResult(undefined);
      setError(err);
    } finally {
      if (request === latest.current) setLoading(false);
    }
  }

  useEffect(() => {
    void read(applied, 1);
    return () => { latest.current += 1; };
  }, [api, created]);

  function submit(event: FormEvent) {
    event.preventDefault();
    setWithdrawn(undefined);
    const filters = { ...form, role: form.role.trim() };
    setForm(filters);
    void read(filters, 1);
  }

  function closed(outcome: "kept" | "withdrawn" | "unknown") {
    const policy = leaving;
    setLeaving(undefined);
    if (outcome === "kept") return;
    setWithdrawn(outcome === "withdrawn" ? policy?.name : undefined);
    // The last policy of the last page leaves that page empty.
    void read(applied, result && result.items.length === 1 && result.page > 1 ? result.page - 1 : result?.page ?? 1);
  }

  return (
    <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("policies.list.title")}>
      <div className={referencePanelHeadingClass}><div><h3>{t("policies.list.title")}</h3><p>{t("policies.list.hint")}</p></div></div>
      <Form className={referenceTableToolbarClass} onSubmit={submit} aria-label={t("policies.list.filters")}>
        <Label className={toolbarDateClass}><span>{t("policies.columns.role")}</span><Input type="search" maxLength={256} value={form.role} onChange={(event) => { const { value } = event.target; setForm((f) => ({ ...f, role: value })); }} /></Label>
        <Label className={toolbarDateClass}>
          <span>{t("policies.columns.effect")}</span>
          <Select value={form.effect} onChange={(event) => { const { value } = event.target; setForm((f) => ({ ...f, effect: value })); }}>
            <option value="">{t("policies.list.anyEffect")}</option>
            <option value="allow">{t("policies.form.allow")}</option>
            <option value="deny">{t("policies.form.deny")}</option>
          </Select>
        </Label>
        <Button type="submit" disabled={loading}>{t("policies.list.submit")}</Button>
      </Form>
      {withdrawn ? <div className="[margin:0_var(--ob-reference-card-padding-x)_1rem]"><Alert tone="success" role="status">{t("policies.withdraw.done", { name: withdrawn })}</Alert></div> : null}
      {loading && !result ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("common.loading")}</p> : null}
      {error ? <div className="[margin:0_var(--ob-reference-card-padding-x)_1rem]"><Notice error={error} /></div> : null}
      {result && result.items.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("policies.list.empty")}</p> : null}
      {result && result.items.length > 0 ? <PolicyTable caption={t("policies.list.title")} rows={result.items.map((policy) => ({ policy }))} busy={loading}
        gesture={(policy) => <GatedButton capability="policies.withdraw" disabled={loading} aria-label={t("policies.withdraw.openNamed", { name: policy.name })} onClick={() => { setWithdrawn(undefined); setLeaving(policy); }}>{t("policies.withdraw.open")}</GatedButton>} /> : null}
      {result && result.totalItems > 0 ? (
        <ReferencePager page={result.page} pageSize={result.pageSize} totalItems={result.totalItems} noun={t("policies.list.noun")} onPage={(page) => void read(applied, page)} />
      ) : null}
      <p data-slot="hint" className={cn(hintClass, "[padding:0_var(--ob-reference-card-padding-x)_1rem]")}>{t("policies.recorded")}</p>
      {leaving ? <PolicyWithdrawal key={leaving.id} policy={leaving} onClose={closed} /> : null}
    </section>
  );
}
