// The second factor the server asks for before a gesture that gives an access: the 428 of the accounts
// (ADR-0229) and of the policies (ADR-0231, ADR-0232).

export interface ProofChallenge {
  challenge: string;
  factors: ("totp" | "webauthn")[];
  webauthn?: unknown;
  expiresAt: number;
}

const isText = (v: unknown): v is string => typeof v === "string" && v !== "";
const isCount = (v: unknown) => Number.isSafeInteger(v) && Number(v) >= 0;
const fields = (v: unknown) => (v && typeof v === "object" ? v : {}) as Record<string, unknown>;

// readProofChallenge reads the body of a 428, keeping the factors this page can answer with.
export function readProofChallenge(value: unknown, now: number): ProofChallenge | undefined {
  const v = fields(value);
  if (!isText(v.challenge) || !isCount(v.expiresIn) || !Array.isArray(v.factors)) return undefined;
  const key = isText(fields(fields(v.webauthn).publicKey).challenge);
  const factors = (["totp", "webauthn"] as const).filter((f) => (v.factors as unknown[]).includes(f) && (f === "totp" || key));
  return factors.length === 0 ? undefined : { challenge: v.challenge, factors, webauthn: v.webauthn, expiresAt: now + Number(v.expiresIn) * 1000 };
}
