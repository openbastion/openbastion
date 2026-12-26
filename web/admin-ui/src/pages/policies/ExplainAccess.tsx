import { FormEvent, useRef, useState } from "react";
import { Alert, FormField, Input, Select, hintClass } from "@openbastion/ui";
import { useCapabilities } from "../../shared/capabilities";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { FormCard } from "../../shared/ui/FormCard";
import { validUserPage } from "../accounts/userAccounts";
import { OutcomeBadge, PolicyTable } from "./PolicyTable";
import { SupposedFields } from "./PolicyConditions";
import { nothingSupposed, readRoleNames, supposed, validExplanation, type Explanation, type SupposedDraft } from "./policyData";

interface Question { about: "roles" | "user"; roles: string; username: string; resource: string; action: string; context: SupposedDraft }

// "Why this access?" (POST /policies/explain, ADR-0225): for roles, or for an account with the roles
// it has now. The answer is that of the policies; the screen says what it leaves out.
export function ExplainAccess() {
  const { api } = useSignedIn();
  const { t } = useAppTranslation();
  const { can } = useCapabilities();
  const [q, setQ] = useState<Question>({ about: "roles", roles: "", username: "", resource: "", action: "session:create", context: nothingSupposed });
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState<unknown>();
  const [answer, setAnswer] = useState<Explanation>();
  const latest = useRef(0);

  // An answer stays next to the question it answers: changing one takes the other away.
  function set(change: Partial<Question>) {
    latest.current += 1;
    setQ((old) => ({ ...old, ...change }));
    setAsking(false);
    setAnswer(undefined);
    setError(undefined);
  }

  async function userId(username: string): Promise<string> {
    const page = await api.request<unknown>("GET", `/directory/users/search?${new URLSearchParams({ page: "1", q: username }).toString()}`);
    if (!validUserPage(page, 1)) throw new Error(t("policies.unreadable"));
    const account = page.items.find((user) => user.username === username);
    if (account) return account.id;
    const near = page.items.slice(0, 5).map((user) => user.username).join(", ");
    throw new Error(near ? t("policies.explain.near", { username, near }) : t("policies.explain.unknownUser", { username }));
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    const request = ++latest.current;
    setAsking(true);
    setError(undefined);
    setAnswer(undefined);
    try {
      const ofUser = q.about === "user";
      const subject = ofUser ? { userId: await userId(q.username.trim()) } : { roles: readRoleNames(q.roles) };
      if (request !== latest.current) return;
      const response = await api.request<unknown>("POST", "/policies/explain", { ...subject, resource: q.resource.trim(), action: q.action.trim(), ...supposed(q.context) });
      if (request !== latest.current) return;
      if (!validExplanation(response, ofUser)) throw new Error(t("policies.unreadable"));
      setAnswer(response);
    } catch (err) {
      if (request === latest.current) setError(err);
    } finally {
      if (request === latest.current) setAsking(false);
    }
  }

  return (
    <FormCard
      label={t("policies.explain.title")}
      title={t("policies.explain.title")}
      hint={t("policies.explain.hint")}
      submitLabel={t("policies.explain.submit")}
      submittingLabel={t("policies.explain.submitting")}
      submitting={asking}
      onSubmit={submit}
      error={error}
      footer={answer ? <Answer answer={answer} /> : null}
    >
      {can("users.read") ? (
        <FormField id="explain-about" label={t("policies.explain.about")}>
          <Select value={q.about} onChange={(event) => set({ about: event.target.value as Question["about"] })}>
            <option value="roles">{t("policies.explain.aboutRoles")}</option>
            <option value="user">{t("policies.explain.aboutUser")}</option>
          </Select>
        </FormField>
      ) : null}
      {q.about === "user" ? (
        <FormField id="explain-user" label={t("policies.explain.username")} description={t("policies.explain.usernameHelp")} required>
          <Input maxLength={128} value={q.username} onChange={(event) => set({ username: event.target.value })} />
        </FormField>
      ) : (
        <FormField id="explain-roles" label={t("policies.explain.roles")} description={t("policies.explain.rolesHelp")} required>
          <Input value={q.roles} onChange={(event) => set({ roles: event.target.value })} />
        </FormField>
      )}
      <FormField id="explain-resource" label={t("policies.explain.resource")} description={t("policies.explain.resourceHelp")} required>
        <Input maxLength={256} value={q.resource} onChange={(event) => set({ resource: event.target.value })} />
      </FormField>
      <FormField id="explain-action" label={t("policies.explain.action")} required>
        <Input maxLength={256} value={q.action} onChange={(event) => set({ action: event.target.value })} />
      </FormField>
      <SupposedFields id="explain" value={q.context} onChange={(change) => set({ context: { ...q.context, ...change } })} />
    </FormCard>
  );
}

function Answer({ answer }: { answer: Explanation }) {
  const { t, i18n } = useAppTranslation();
  return (
    <div className="grid gap-3 min-w-0">
      <p role="status"><OutcomeBadge outcome={answer.outcome} /> {t(`policies.explain.because.${answer.outcome}`)}</p>
      {answer.unmet ? <p>{t("policies.explain.unmet", { kinds: answer.unmet.map((kind) => t(`conditions.kinds.${kind}`)).join(", ") })}</p> : null}
      {answer.allowedUntil ? <p>{t("policies.explain.until", { when: new Date(answer.allowedUntil).toLocaleString(i18n.language) })}</p> : null}
      <p data-slot="hint" className={hintClass}>{answer.roles.length > 0 ? t("policies.explain.withRoles", { roles: answer.roles.join(", ") }) : t("policies.explain.noRole")}</p>
      {answer.userActive === false ? <Alert tone="warning">{t("policies.explain.inactive")}</Alert> : null}
      {answer.policies.length > 0 ? <PolicyTable caption={t("policies.explain.policies")} rows={answer.policies} /> : null}
      {answer.totalPolicies > answer.policies.length ? <p>{t("policies.shown", { shown: answer.policies.length, total: answer.totalPolicies })}</p> : null}
      <p data-slot="hint" className={hintClass}>{t("policies.explain.limits")}</p>
    </div>
  );
}
