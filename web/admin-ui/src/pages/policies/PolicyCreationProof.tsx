import { useState } from "react";
import { Alert, Sheet, SheetContent, SheetDescription, SheetTitle } from "@openbastion/ui";
import type { Credentials } from "@openbastion/auth-ui";
import { ApiError } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";
import type { ProofChallenge } from "../../shared/proofChallenge";
import { SecondFactorProof } from "../../shared/ui/SecondFactorProof";
import { PolicyTerms } from "./PolicyTable";
import type { Candidate } from "./policyData";

const words = ["second_factor_not_enrolled", "second_factor_refused"];

// creationRefusal puts in words what the second factor of a creation refuses; any other error is shown as it is.
export function creationRefusal(err: unknown, t: (key: string, values: Record<string, unknown>) => string): unknown {
  if (!(err instanceof ApiError)) return err;
  if (err.status === 428) return new Error(t("secondFactor.proof.noFactor", {}));
  if (err.status === 429) return new Error(t(`policies.proof.errors.${err.message === "second_factor_locked" ? "second_factor_locked" : "busy"}`, { seconds: err.retryAfter ?? 60 }));
  return words.includes(err.message) ? new Error(t(`policies.proof.errors.${err.message}`, {})) : err;
}

// The second factor of a policy that gives an access (ADR-0232). It shows the policy the server was asked
// for, over the form, which cannot be edited meanwhile: the proof is good for this one only.
export function PolicyCreationProof({ policy, challenge, credentials, working, onProof, onExpired, onCancel }: {
  policy: Candidate;
  challenge: ProofChallenge;
  credentials?: Credentials;
  working: boolean;
  onProof: (proof: Record<string, unknown>) => void;
  onExpired: () => void;
  onCancel: () => void;
}) {
  const { t } = useAppTranslation();
  const [error, setError] = useState<string>();
  return (
    <Sheet open onOpenChange={(open) => { if (!open && !working) onCancel(); }}>
      <SheetContent side="right" className="w-[min(46rem,calc(100vw-1.5rem))] max-sm:w-full" aria-busy={working}>
        <SheetTitle>{t("policies.proof.title", { name: policy.name })}</SheetTitle>
        <SheetDescription>{t("policies.proof.description")}</SheetDescription>
        <PolicyTerms policy={policy} />
        {error ? <Alert tone="danger">{error}</Alert> : null}
        <SecondFactorProof why={t("policies.proof.why")} challenge={challenge} credentials={credentials} working={working}
          onCancel={onCancel} onError={setError}
          onProof={(proof) => (Date.now() >= challenge.expiresAt ? onExpired() : onProof({ challenge: challenge.challenge, ...proof }))} />
      </SheetContent>
    </Sheet>
  );
}
