import { FormEvent, useRef, useState } from "react";
import { Alert, FormField, Input, Select } from "@openbastion/ui";
import { useCapabilities } from "../../shared/capabilities";
import { useSignedIn } from "../../shared/session";
import { FormCard } from "../../shared/ui/FormCard";
import { GatedButton } from "../../shared/ui/GatedButton";
import { useAppTranslation } from "../../shared/i18n";
import { ExplainAccess } from "./ExplainAccess";
import { PolicyList } from "./PolicyList";
import { OutcomeBadge, PolicyTable } from "./PolicyTable";
import { isExact, validSimulation, type Overlaps, type Simulation } from "./policyData";

// The "Politiques" tab of Privileged access: the tab carries the heading and the resource patterns.
// Reading the policies and creating them are two rights (ADR-0225): each part follows its own.
export function Policies() {
  const { visible, status } = useCapabilities();
  const [created, setCreated] = useState(0);
  const mayRead = status !== "loading" && visible("policies.read");
  return (
    <div className="grid gap-[1.25rem] min-w-0">
      {mayRead ? <PolicyList created={created} /> : null}
      {mayRead ? <ExplainAccess /> : null}
      {visible("policies.create", "policies.read") ? <PolicyForm onCreated={() => setCreated((n) => n + 1)} /> : null}
    </div>
  );
}

const blank = { name: "", role: "", resourcePattern: "", actionPattern: "", effect: "allow" };
const noQuestion = { resource: "", action: "" };

// Creating a policy (POST /policies), and trying it first (POST /policies/simulate, which creates
// nothing). Who created it is the Gateway's verified identity, never this form.
export function PolicyForm({ onCreated }: { onCreated?: () => void } = {}) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const { can, visible } = useCapabilities();
  const mayCreate = visible("policies.create"); // else the form only tries
  const [f, setF] = useState(blank);
  const [question, setQuestion] = useState(noQuestion);
  const [busy, setBusy] = useState<"create" | "try">();
  const [error, setError] = useState<unknown>();
  const [ok, setOk] = useState<string>();
  const [trial, setTrial] = useState<{ result: Simulation; asked?: { resource: string; action: string } }>();
  const form = useRef<HTMLDivElement>(null);
  const latest = useRef(0);

  // What a trial says is about the policy it tried: a change of the form takes it away.
  function changed() {
    latest.current += 1;
    setTrial(undefined);
    setError(undefined);
    setOk(undefined);
    if (busy === "try") setBusy(undefined);
  }
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => { changed(); setF({ ...f, [k]: e.target.value }); };
  const ask = (k: keyof typeof question) => (e: { target: { value: string } }) => { changed(); setQuestion({ ...question, [k]: e.target.value }); };

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!mayCreate) return tryIt();
    changed();
    setBusy("create");
    try {
      const name = f.name;
      await api.request("POST", "/policies", f);
      setOk(t("policies.created", { name }));
      setF(blank);
      setQuestion(noQuestion);
      onCreated?.();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(undefined);
    }
  }

  async function tryIt() {
    if (!form.current?.querySelector("form")?.reportValidity()) return;
    changed();
    const request = ++latest.current;
    // Asked of the policy itself when its patterns are exact, else of what was typed for it.
    const resource = question.resource.trim() || (isExact(f.resourcePattern) ? f.resourcePattern : "");
    const action = question.action.trim() || (isExact(f.actionPattern) ? f.actionPattern : "");
    const asked = resource && action ? { resource, action } : undefined;
    setBusy("try");
    try {
      const result = await api.request<unknown>("POST", "/policies/simulate", { policy: f, questions: asked ? [{ roles: [f.role], ...asked }] : [] });
      if (request !== latest.current) return;
      if (!validSimulation(result, asked ? 1 : 0)) throw new Error(t("policies.unreadable"));
      setTrial({ result, asked });
    } catch (err) {
      if (request === latest.current) setError(err);
    } finally {
      if (request === latest.current) setBusy(undefined);
    }
  }

  return (
    <div ref={form} className="contents">
      <FormCard
        label={t(mayCreate ? "policies.form.label" : "policies.try.submit")}
        title={t(mayCreate ? "policies.form.title" : "policies.try.submit")}
        hint={t("policies.form.lasting")}
        submitLabel={t(mayCreate ? "policies.form.submit" : "policies.try.submit")}
        onSubmit={submit}
        submitting={busy !== undefined}
        error={error}
        ok={ok}
        footer={
          <>
            {f.effect === "deny" ? <Alert tone="warning">{t("policies.form.denyWarning")}</Alert> : null}
            {trial ? <Trial {...trial} role={f.role} /> : null}
          </>
        }
        secondaryAction={mayCreate ? <GatedButton capability="policies.read" type="button" disabled={busy !== undefined} onClick={() => void tryIt()}>{t("policies.try.submit")}</GatedButton> : undefined}
      >
        <FormField id="policy-name" label={t("policies.form.name")} required>
          <Input value={f.name} onChange={set("name")} />
        </FormField>
        <FormField id="policy-role" label={t("policies.form.role")} required>
          <Input value={f.role} onChange={set("role")} />
        </FormField>
        <FormField id="policy-resource" label={t("policies.form.resourcePattern")} required>
          <Input value={f.resourcePattern} onChange={set("resourcePattern")} />
        </FormField>
        <FormField id="policy-action" label={t("policies.form.actionPattern")} description={t("policies.form.actionPatternHelp")} required>
          <Input value={f.actionPattern} onChange={set("actionPattern")} />
        </FormField>
        <FormField id="policy-effect" label={t("policies.form.effect")}>
          <Select value={f.effect} onChange={set("effect")}>
            <option value="allow">{t("policies.form.allow")}</option>
            <option value="deny">{t("policies.form.deny")}</option>
          </Select>
        </FormField>
        {can("policies.read") ? (
          <>
            <FormField id="policy-try-resource" label={t("policies.try.resource")} description={t("policies.try.help")}>
              <Input maxLength={256} value={question.resource} onChange={ask("resource")} />
            </FormField>
            <FormField id="policy-try-action" label={t("policies.try.action")}>
              <Input maxLength={256} value={question.action} onChange={ask("action")} />
            </FormField>
          </>
        ) : null}
      </FormCard>
    </div>
  );
}

function Trial({ result, asked, role }: { result: Simulation; asked?: { resource: string; action: string }; role: string }) {
  const { t } = useAppTranslation();
  const { refusal, redundant, overlaps, questions } = result;
  const overlapping = (which: Overlaps, title: string) => which.total === 0 ? null : (
    <div className="grid gap-2 min-w-0">
      <p>{title}</p>
      <PolicyTable caption={title} rows={which.policies.map((policy) => ({ policy }))} />
      {which.total > which.policies.length ? <p>{t("policies.shown", { shown: which.policies.length, total: which.total })}</p> : null}
    </div>
  );
  return (
    <section className="grid gap-3 min-w-0" aria-label={t("policies.try.title")}>
      <h4 className="m-0">{t("policies.try.title")}</h4>
      {refusal ? <Alert tone="danger">{t(`policies.try.refusals.${refusal}`)}</Alert> : <p role="status">{t("policies.try.accepted")}</p>}
      {asked ? (
        <p>
          {t("policies.try.question", { role, ...asked })} {t("policies.try.before")} <OutcomeBadge outcome={questions[0].before.outcome} />{" "}
          {t("policies.try.after")} <OutcomeBadge outcome={questions[0].after.outcome} />
        </p>
      ) : <p>{t("policies.try.noQuestion")}</p>}
      {redundant ? <Alert tone="warning">{t("policies.try.redundant", { name: redundant.name })}</Alert> : null}
      {overlapping(overlaps.sameRole, t("policies.try.sameRole"))}
      {overlapping(overlaps.otherRoles, t("policies.try.otherRoles"))}
      {overlaps.sameRole.total + overlaps.otherRoles.total === 0 ? <p>{t("policies.try.noOverlap")}</p> : null}
    </section>
  );
}
