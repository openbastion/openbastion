import { useCallback, useEffect, useState } from "react";
import { Button, Input, Label } from "@openbastion/ui";

export type LoginApprovalApi = {
  request<T = unknown>(method: "GET" | "POST", path: string, body?: Record<string, unknown>): Promise<T>;
};

type LoginApproval = {
  id: string;
  requestedAt: string;
  expiresAt: string;
  application: "admin" | "user" | "unknown";
  sourceAddress?: string;
};

export type LoginApprovalInboxText = {
  title: string;
  description: (application: string, sourceAddress: string) => string;
  numberLabel: string;
  numberHint: string;
  approve: string;
  deny: string;
  unavailable: string;
  approved: string;
  denied: string;
};

// The active account's pending login request. The server derives the account from the verified
// bearer token; this component never chooses or sends a user ID. Polling is deliberately 10s.
export function LoginApprovalInbox({ api, text }: { api: LoginApprovalApi; text: LoginApprovalInboxText }) {
  const [approval, setApproval] = useState<LoginApproval>();
  const [number, setNumber] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const refresh = useCallback(async () => {
    try {
      const response = await api.request<{ items?: LoginApproval[] }>("GET", "/auth/me/login-approvals");
      const next = Array.isArray(response?.items) && response.items.length === 1 ? response.items[0] : undefined;
      setApproval(next && Date.parse(next.expiresAt) > Date.now() ? next : undefined);
      if (!next) setNumber("");
    } catch {
      setApproval(undefined);
    }
  }, [api]);

  useEffect(() => {
    let live = true;
    const poll = async () => {
      try {
        const response = await api.request<{ items?: LoginApproval[] }>("GET", "/auth/me/login-approvals");
        if (!live) return;
        const next = Array.isArray(response?.items) && response.items.length === 1 ? response.items[0] : undefined;
        setApproval(next && Date.parse(next.expiresAt) > Date.now() ? next : undefined);
        if (!next) setNumber("");
      } catch {
        if (live) setApproval(undefined);
      }
    };
    void poll();
    const timer = window.setInterval(() => { void poll(); }, 10_000);
    return () => { live = false; window.clearInterval(timer); };
  }, [api]);

  async function decide(decision: "approve" | "deny") {
    if (!approval || busy || (decision === "approve" && !/^\d{2}$/.test(number))) return;
    setBusy(true);
    setError(undefined);
    try {
      await api.request("POST", "/auth/me/login-approvals/" + encodeURIComponent(approval.id), {
        decision,
        ...(decision === "approve" ? { number } : {}),
      });
      setApproval(undefined);
      setNumber("");
      setError(decision === "approve" ? text.approved : text.denied);
      await refresh();
    } catch {
      setError(text.unavailable);
      await refresh();
    } finally {
      setBusy(false);
    }
  }

  if (!approval) return null;
  const application = approval.application === "admin" ? "Admin UI" : approval.application === "user" ? "User Portal" : "Unknown client";
  return (
    <section className="mx-auto mb-4 grid w-full max-w-5xl gap-3 rounded-xl border border-amber-500/40 bg-amber-50 p-4 text-slate-900 dark:bg-amber-950/30 dark:text-slate-100" role="region" aria-live="polite" aria-label={text.title}>
      <div className="grid gap-1">
        <h2 className="m-0 text-base font-semibold">{text.title}</h2>
        <p className="m-0 text-sm">{text.description(application, approval.sourceAddress || "—")}</p>
      </div>
      <div className="flex flex-wrap items-end gap-3">
        <div className="grid min-w-40 gap-1">
          <Label htmlFor="login-approval-number">{text.numberLabel}</Label>
          <Input id="login-approval-number" value={number} onChange={(event) => setNumber(event.currentTarget.value.replace(/\D/g, "").slice(0, 2))} inputMode="numeric" autoComplete="off" placeholder={text.numberHint} maxLength={2} disabled={busy} />
        </div>
        <Button type="button" onClick={() => void decide("approve")} disabled={busy || !/^\d{2}$/.test(number)}>{text.approve}</Button>
        <Button type="button" variant="secondary" onClick={() => void decide("deny")} disabled={busy}>{text.deny}</Button>
      </div>
      {error ? <p className="m-0 text-sm" role="status">{error}</p> : null}
    </section>
  );
}
