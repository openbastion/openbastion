import { FormEvent, useRef, useState } from "react";
import { Alert, Badge, type BadgeTone, Button, Input, Label, Select, Textarea, formActionsClass, hintClass } from "@openbastion/ui";
import { Account, ApiError, CommandOutcome, CommandPolicy, CommandTrial } from "../../shared/api";
import { Modal } from "../../shared/ui/Modal";
import { accountDialogFormClass } from "./account-dialog-classes";
import { useAppTranslation } from "../../shared/i18n";

const maxRules = 64;
const maxLines = 20;
const tones: Record<CommandTrial["effect"], BadgeTone> = { sent: "success", alerted: "warning", reviewed: "warning", refused: "danger" };

// The words of the judge (pkg/cmdpolicy/judge); one that is not here is shown as it comes.
const unreadableKeys: Record<string, string> = {
  "the shell syntax is not understood": "syntax",
  "the name of a command is computed": "name",
  "a word that a rule compares is computed": "argument",
  "the text given to a shell is computed or not understood": "text",
  "what a launcher runs is computed or not understood": "launcher",
  "the line recalls the history of the shell": "history",
  "the line is too long": "length",
  "too many constructs are open or nested": "nesting",
  "it holds a letter outside ASCII, which a shell may take for a key": "letter",
};

type Draft = { key: number; command: string; outcome: CommandOutcome };
type Tried = { line: string; command?: string; result: CommandTrial };

function messageOf(err: unknown): string {
  return err instanceof ApiError ? `${err.status} — ${err.message}` : String((err as Error)?.message ?? err);
}

// The command policy of an SSH or Kubernetes account (ADR-0228). The Vault validates it and answers the trial with
// the code the SSH Proxy runs: nothing is judged here.
export function CommandPolicyDialog({
  account,
  onSave,
  onTry,
  onCancel,
}: {
  account: Account;
  onSave: (policy: CommandPolicy) => Promise<void>;
  onTry: (policy: CommandPolicy, lines: string[]) => Promise<CommandTrial[]>;
  onCancel: () => void;
}) {
  const { t } = useAppTranslation();
  const nextKey = useRef(0);
  const [rules, setRules] = useState<Draft[]>(() => (account.commandPolicy?.rules ?? []).map((r) => ({ ...r, key: nextKey.current++ })));
  const [otherwise, setOtherwise] = useState<CommandPolicy["otherwise"]>(account.commandPolicy?.otherwise ?? "allow");
  const [text, setText] = useState("");
  const [tried, setTried] = useState<Tried[]>();
  const [working, setWorking] = useState(false);
  const [problem, setProblem] = useState<string>();
  const blocking = otherwise === "deny" || rules.some((r) => r.outcome === "deny" || r.outcome === "review");

  // An answer holds for the policy and the lines it was given for.
  function changed() {
    setTried(undefined);
    setProblem(undefined);
  }

  function update(key: number, patch: Partial<Draft>) {
    setRules((current) => current.map((r) => (r.key === key ? { ...r, ...patch } : r)));
    changed();
  }

  async function run(action: (policy: CommandPolicy) => Promise<void>) {
    if (rules.some((r) => !r.command.trim())) {
      setProblem(t("accounts.commandPolicy.problems.noCommand"));
      return;
    }
    setProblem(undefined);
    setWorking(true);
    try {
      await action({ rules: rules.map(({ command, outcome }) => ({ command, outcome })), otherwise });
    } catch (err) {
      setProblem(messageOf(err));
    } finally {
      setWorking(false);
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    void run(async (policy) => {
      await onSave(policy);
      onCancel();
    });
  }

  function tryLines() {
    const lines = text.replace(/\n+$/, "").split("\n");
    setTried(undefined);
    if (!text.trim()) {
      setProblem(t("accounts.commandPolicy.problems.noLine"));
      return;
    }
    if (lines.length > maxLines) {
      setProblem(t("accounts.commandPolicy.problems.tooManyLines", { max: maxLines }));
      return;
    }
    void run(async (policy) => {
      const results = await onTry(policy, lines);
      setTried(results.map((result, i) => ({ line: lines[i], command: policy.rules[result.rule - 1]?.command, result })));
    });
  }

  function why({ command, result }: Tried): string {
    const key = unreadableKeys[result.unreadable];
    const unreadable = key ? t(`accounts.commandPolicy.unreadable.${key}`) : result.unreadable;
    const reasons: string[] = [];
    if (result.rule > 0) reasons.push(t("accounts.commandPolicy.byRule", { rank: result.rule, command }));
    if (result.otherwise) reasons.push(t("accounts.commandPolicy.byOtherwise"));
    if (unreadable) reasons.push(result.effect === "refused" ? unreadable : t("accounts.commandPolicy.unverified", { why: unreadable }));
    if (result.open) reasons.push(t("accounts.commandPolicy.open"));
    return reasons.join(" ; ");
  }

  const title = t("accounts.commandPolicy.title", { id: account.id });
  return (
    <Modal open onOpenChange={(open) => { if (!open && !working) onCancel(); }} title={title} description={t("accounts.commandPolicy.description")}>
      <form className={accountDialogFormClass} onSubmit={submit} aria-label={title}>
        <fieldset disabled={working}>
          <legend>{t("accounts.commandPolicy.rules")}</legend>
          {rules.length === 0 ? <p className="m-0">{t("accounts.commandPolicy.empty")}</p> : null}
          {rules.map((rule, i) => (
            <div key={rule.key} className="grid grid-cols-[minmax(0,1fr)_9rem_auto] items-center gap-[var(--ob-space-2)] max-[40rem]:grid-cols-1">
              <Input
                value={rule.command}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
                maxLength={200}
                className="font-mono"
                aria-label={t("accounts.commandPolicy.rule", { rank: i + 1 })}
                aria-describedby="command-policy-rule-hint"
                onChange={(event) => update(rule.key, { command: event.target.value })}
              />
              <Select
                value={rule.outcome}
                aria-label={t("accounts.commandPolicy.outcome", { rank: i + 1 })}
                onChange={(event) => update(rule.key, { outcome: event.target.value as CommandOutcome })}
              >
                {(["allow", "alert", "review", "deny"] as const).map((o) => <option key={o} value={o}>{t(`accounts.commandPolicy.outcomes.${o}`)}</option>)}
              </Select>
              <Button
                type="button"
                variant="secondary"
                aria-label={t("accounts.commandPolicy.remove", { rank: i + 1 })}
                onClick={() => { setRules((current) => current.filter((r) => r.key !== rule.key)); changed(); }}
              >
                {t("accounts.sshTunnelPolicy.remove")}
              </Button>
            </div>
          ))}
          <p id="command-policy-rule-hint" data-slot="hint" className={hintClass}>{t("accounts.commandPolicy.ruleHint")}</p>
          <div>
            <Button
              type="button"
              variant="secondary"
              disabled={rules.length >= maxRules}
              onClick={() => { setRules((current) => [...current, { key: nextKey.current++, command: "", outcome: "deny" }]); changed(); }}
            >
              {t("accounts.commandPolicy.add")}
            </Button>
          </div>
          <Label>
            {t("accounts.commandPolicy.otherwise")}
            <Select value={otherwise} onChange={(event) => { setOtherwise(event.target.value as CommandPolicy["otherwise"]); changed(); }}>
              {(["allow", "deny"] as const).map((o) => <option key={o} value={o}>{t(`accounts.commandPolicy.outcomes.${o}`)}</option>)}
            </Select>
          </Label>
        </fieldset>
        {blocking ? <Alert tone="warning">{t("accounts.commandPolicy.blocking")}</Alert> : null}
        <fieldset disabled={working}>
          <legend>{t("accounts.commandPolicy.trial")}</legend>
          <Label>
            {t("accounts.commandPolicy.lines")}
            <Textarea
              value={text}
              rows={3}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              className="font-mono"
              aria-describedby="command-policy-lines-hint"
              onChange={(event) => { setText(event.target.value); changed(); }}
            />
          </Label>
          <p id="command-policy-lines-hint" data-slot="hint" className={hintClass}>{t("accounts.commandPolicy.linesHint", { max: maxLines })}</p>
          <div><Button type="button" variant="secondary" onClick={tryLines}>{t("accounts.commandPolicy.try")}</Button></div>
          <div role="status" aria-label={t("accounts.commandPolicy.results")}>
            {tried ? (
              <ol className="grid gap-[var(--ob-space-2)] m-0 p-0 list-none">
                {tried.map((one, i) => (
                  <li key={i} className="flex flex-wrap items-center gap-[var(--ob-space-2)]">
                    <Badge tone={tones[one.result.effect]}>{t(`accounts.commandPolicy.effects.${one.result.effect}`)}</Badge>
                    <code className="[overflow-wrap:anywhere]">{one.line || t("accounts.commandPolicy.emptyLine")}</code>
                    <span className="text-fg-secondary">{why(one)}</span>
                  </li>
                ))}
              </ol>
            ) : null}
          </div>
        </fieldset>
        <p data-slot="hint" className={hintClass}>{t("accounts.commandPolicy.connections")}</p>
        {problem ? <Alert tone="danger">{problem}</Alert> : null}
        <div className={formActionsClass}>
          <Button type="button" disabled={working} onClick={onCancel}>{t("common.actions.cancel")}</Button>
          <Button type="submit" variant="primary" disabled={working}>
            {working ? t("common.actions.working") : t("accounts.commandPolicy.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
