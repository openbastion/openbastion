import { FormEvent, useEffect, useRef, useState } from "react";
import { Alert, Button, Form, FormField, Input, Sheet, SheetContent, SheetDescription, SheetTitle, formActionsClass } from "@openbastion/ui";
import type { Credentials } from "@openbastion/auth-ui";
import { ApiError } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";
import { Notice } from "../../shared/Notice";
import { readProofChallenge, type ProofChallenge } from "../../shared/proofChallenge";
import { useSignedIn } from "../../shared/session";
import { SecondFactorProof } from "../../shared/ui/SecondFactorProof";
import { maxReasonBytes, minReasonCharacters, validReason } from "../sessions/BulkTermination";
import { EffectBadge } from "./PolicyTable";
import { Trial } from "./Trial";
import { isExact, validPolicy, validSimulation, withdrawalRefusals, type Policy, type Simulation } from "./policyData";

const words = ["forbidden", "no_such_policy", "locks_author_out", "second_factor_unavailable", "second_factor_not_enrolled", "second_factor_refused"];

type Translate = (key: string, values: Record<string, unknown>) => string;

function refusalText(err: ApiError, t: Translate): string {
  if (err.status === 429) return t(`policies.withdraw.errors.${err.message === "second_factor_locked" ? "second_factor_locked" : "busy"}`, { seconds: err.retryAfter ?? 60 });
  if (words.includes(err.message)) return t(`policies.withdraw.errors.${err.message}`, {});
  return t("policies.withdraw.errors.refused", { status: err.status, message: err.message });
}

// Withdrawing a policy (ADR-0231): what it would change, tried by the server when the window opens, the
// reason, and for a denial the administrator's second factor, which the server asks for (428). The
// proof goes with the very request it was asked for, which cannot be edited meanwhile.
export function PolicyWithdrawal({ policy, credentials, onClose }: { policy: Policy; credentials?: Credentials; onClose: (outcome: "kept" | "withdrawn" | "unknown") => void }) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const exact = isExact(policy.resourcePattern) && isExact(policy.actionPattern);
  const [question, setQuestion] = useState({ resource: isExact(policy.resourcePattern) ? policy.resourcePattern : "", action: isExact(policy.actionPattern) ? policy.actionPattern : "" });
  const [trial, setTrial] = useState<{ result: Simulation; asked?: { resource: string; action: string } }>();
  const [trialError, setTrialError] = useState<unknown>();
  const [reason, setReason] = useState("");
  const [asked, setAsked] = useState<{ reason: string; challenge: ProofChallenge }>();
  const [error, setError] = useState<string>();
  const [working, setWorking] = useState(false);
  // over: nothing more can be done here, and the list is not, or may not be, as it was read.
  const [over, setOver] = useState(false);
  const inFlight = useRef(false);
  const latest = useRef(0);
  const proofForm = useRef<HTMLFormElement>(null);

  async function tryIt() {
    const request = ++latest.current;
    const resource = question.resource.trim();
    const action = question.action.trim();
    const about = resource && action ? { resource, action } : undefined;
    setTrial(undefined);
    setTrialError(undefined);
    try {
      const result = await api.request<unknown>("POST", "/policies/simulate", { withdraw: policy.id, questions: about ? [{ roles: [policy.role], ...about }] : [] });
      if (request !== latest.current) return;
      if (!validSimulation(result, about ? 1 : 0, withdrawalRefusals)) throw new Error(t("policies.unreadable"));
      setTrial({ result, asked: about });
    } catch (err) {
      if (request === latest.current) setTrialError(err);
    }
  }

  useEffect(() => {
    void tryIt();
    return () => { latest.current += 1; };
  }, []);

  useEffect(() => { if (asked) proofForm.current?.querySelector<HTMLElement>("input, button")?.focus(); }, [asked]);

  async function send(why: string, proof?: Record<string, unknown>) {
    if (inFlight.current) return;
    inFlight.current = true;
    setWorking(true);
    setError(undefined);
    try {
      const answer = await api.request<unknown>("POST", `/policies/${encodeURIComponent(policy.id)}/withdraw`, proof ? { reason: why, proof } : { reason: why });
      if (!validPolicy(answer) || answer.id !== policy.id) throw new Error("not the policy withdrawn");
      onClose("withdrawn");
    } catch (err) {
      const challenge = err instanceof ApiError && err.status === 428 ? readProofChallenge(err.body, Date.now()) : undefined;
      if (challenge) {
        setAsked({ reason: why, challenge });
        return;
      }
      setAsked(undefined);
      if (!(err instanceof ApiError) || err.status >= 500) {
        setError(t("policies.withdraw.errors.uncertain"));
        setOver(true);
      } else {
        setError(err.status === 428 ? t("secondFactor.proof.noFactor") : refusalText(err, t));
        setOver(err.message === "no_such_policy");
      }
    } finally {
      inFlight.current = false;
      setWorking(false);
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (validReason(reason)) void send(reason.trim());
  }

  const leave = () => onClose(over ? "unknown" : "kept");
  const gives = policy.effect === "deny";
  const title = t("policies.withdraw.title", { name: policy.name });
  const field = (k: keyof typeof question) => (event: { target: { value: string } }) => { const { value } = event.target; setQuestion((q) => ({ ...q, [k]: value })); };

  return (
    <Sheet open onOpenChange={(open) => { if (!open && !working) leave(); }}>
      <SheetContent side="right" className="w-[min(46rem,calc(100vw-1.5rem))] max-sm:w-full" aria-busy={working}>
        <SheetTitle>{title}</SheetTitle>
        <SheetDescription>{t("policies.withdraw.description")}</SheetDescription>
        {error ? <Alert tone="danger">{error}</Alert> : null}
        {over ? (
          <div className={formActionsClass}><Button variant="primary" onClick={leave}>{t("common.actions.close")}</Button></div>
        ) : asked ? (
          <SecondFactorProof why={t("policies.withdraw.why")} formRef={proofForm} challenge={asked.challenge} credentials={credentials} working={working}
            onCancel={() => { setAsked(undefined); setError(undefined); }} onError={setError} onProof={(proof) => {
              if (Date.now() >= asked.challenge.expiresAt) {
                setAsked(undefined);
                setError(t("secondFactor.proof.expired"));
              } else void send(asked.reason, { challenge: asked.challenge.challenge, ...proof });
            }} />
        ) : (
          <div className="grid gap-4 min-w-0">
            <dl className="grid grid-cols-[minmax(6rem,0.4fr)_minmax(0,1.6fr)] gap-x-4 gap-y-2 m-0 text-sm [&_dd]:m-0 [&_dd]:[overflow-wrap:anywhere]">
              <dt>{t("policies.columns.effect")}</dt><dd><EffectBadge effect={policy.effect} /></dd>
              <dt>{t("policies.columns.role")}</dt><dd>{policy.role}</dd>
              <dt>{t("policies.columns.resource")}</dt><dd><code>{policy.resourcePattern}</code></dd>
              <dt>{t("policies.columns.action")}</dt><dd><code>{policy.actionPattern}</code></dd>
            </dl>
            <Alert tone={gives ? "warning" : "info"}>{t(gives ? "policies.withdraw.gives" : "policies.withdraw.takes")}</Alert>
            {trial ? <Trial {...trial} role={policy.role} of="withdraw" /> : trialError ? <Notice error={trialError} /> : <p role="status">{t("common.loading")}</p>}
            {exact ? null : (
              <Form className="grid gap-3" aria-label={t("policies.withdraw.check")} onSubmit={(event) => { event.preventDefault(); void tryIt(); }}>
                <FormField id="withdraw-try-resource" label={t("policies.try.resource")} required>
                  <Input maxLength={256} autoComplete="off" spellCheck={false} value={question.resource} onChange={field("resource")} />
                </FormField>
                <FormField id="withdraw-try-action" label={t("policies.try.action")} required>
                  <Input maxLength={256} autoComplete="off" spellCheck={false} value={question.action} onChange={field("action")} />
                </FormField>
                <div className={formActionsClass}><Button type="submit">{t("policies.withdraw.check")}</Button></div>
              </Form>
            )}
            <Form className="grid gap-3" aria-label={title} onSubmit={submit}>
              <FormField id="withdraw-reason" label={t("policies.withdraw.reason")} description={t("policies.withdraw.reasonHelp", { min: minReasonCharacters, max: maxReasonBytes })} required>
                <Input value={reason} autoComplete="off" disabled={working} onChange={(event) => setReason(event.target.value)} />
              </FormField>
              <div className={formActionsClass}>
                <Button disabled={working} onClick={leave}>{t("common.actions.cancel")}</Button>
                <Button type="submit" variant="danger" disabled={working || !validReason(reason)}>{working ? t("common.actions.working") : t("policies.withdraw.confirm")}</Button>
              </div>
            </Form>
          </div>
        )}
      </SheetContent>
    </Sheet>
  );
}
