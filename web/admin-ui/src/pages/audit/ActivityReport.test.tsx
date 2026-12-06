import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { SignedInContext } from "../../shared/session";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { fakeApi } from "../../test-helpers";
import { ActivityReport, periodOf, validReport } from "./ActivityReport";

// 2026-12-04T12:00:00Z: the browser's clock in these tests.
const now = Date.parse("2026-12-04T12:00:00Z");
const severities = { info: 0, low: 0, medium: 1, high: 2, critical: 0, unknown: 0 };
const served = {
  report: {
    version: 1, from: "2026-11-05T00:00:00Z", to: "2026-12-04T11:59:55Z", events_in_period: 42,
    first_event_id: "evt_first", last_event_id: "evt_last", last_event_hash: "ab12",
    by_action: [{ action: "session.create", succeeded: 7, failed: 3 }],
    sessions: [{ protocol: "ssh", created: 7, connected: 6, terminated: 4, expired: 2 }, { protocol: "unknown", created: 1, connected: 0, terminated: 0, expired: 0 }],
    approvals: { requested: 2, approved: 1, rejected: 1 },
    break_glass: { requested: 1, approved: 0, rejected: 1 },
    secret_injections: { completed: 5, failed: 1, outcome_unknown: 2 },
    alerts: { detected: severities, acknowledged: { ...severities, high: 1 } },
  },
  report_digest: "a".repeat(64),
  as_of: "2026-12-04T11:59:58Z",
  coverage: "verified_archives_and_retained_chain",
  scanned_events: 900, archived_events: 300, served_event_id: "evt_served",
};
const query = "from=2026-11-05T00%3A00%3A00Z&to=2026-12-04T11%3A59%3A55Z";

function mount(routes: Record<string, { status?: number; body?: unknown }>, caps = capabilitiesFrom("ready", { "audit.activityReport": true })) {
  const { api, calls } = fakeApi(routes);
  render(
    <SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={caps}><ActivityReport now={() => now} /></CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
  return calls;
}

describe("privileged-activity report (ADR-0160)", () => {
  it("asks for the last 30 days, ended a few seconds before now, and shows what the server counted", async () => {
    const calls = mount({ [`GET /reports/privileged-activity?${query}`]: { body: served } });
    fireEvent.click(screen.getByRole("button", { name: "Générer le relevé" }));
    expect(await screen.findByText("a".repeat(64))).toBeTruthy();
    expect(calls).toHaveLength(1);
    expect(calls[0].path).toBe(`/reports/privileged-activity?${query}`);
    expect(calls[0].body).toBeUndefined();
    expect(screen.getByText("ssh")).toBeTruthy();
    expect(screen.getByText("inconnu (événement sans protocole)")).toBeTruthy();
    expect(screen.getByText(/archives vérifiées et chaîne retenue/)).toBeTruthy();
    expect(screen.getByText(/900 événement\(s\) vérifié\(s\), dont 300 archivé\(s\)/)).toBeTruthy();
    expect(screen.getByText(/5 terminée\(s\) selon l'audit, 1 en échec, 2 au résultat inconnu/)).toBeTruthy();
    expect(screen.getByText("session.create")).toBeTruthy();
  });

  it("says an empty period is a finding, not missing data", async () => {
    const empty = { ...served, report: { ...served.report, events_in_period: 0, by_action: [], sessions: [], first_event_id: undefined, last_event_id: undefined, last_event_hash: undefined } };
    mount({ [`GET /reports/privileged-activity?${query}`]: { body: empty } });
    fireEvent.click(screen.getByRole("button", { name: "Générer le relevé" }));
    expect(await screen.findByText(/Aucun événement dans cette période/)).toBeTruthy();
  });

  it("shows nothing of an answer that is not a report", async () => {
    for (const body of [
      { ...served, report_digest: "not-hex" },
      { ...served, coverage: "partial" },
      { ...served, archived_events: 901 },
      { ...served, report: { ...served.report, version: 2 } },
      { ...served, report: { ...served.report, sessions: [{ protocol: "ssh", created: -1, connected: 0, terminated: 0, expired: 0 }] } },
      { ...served, report: { ...served.report, alerts: { detected: severities } } },
    ]) {
      expect(validReport(body)).toBe(false);
    }
    mount({ [`GET /reports/privileged-activity?${query}`]: { body: { ...served, coverage: "partial" } } });
    fireEvent.click(screen.getByRole("button", { name: "Générer le relevé" }));
    expect((await screen.findByRole("alert")).textContent).toMatch(/Impossible d'obtenir le relevé/);
    expect(screen.queryByText("a".repeat(64))).toBeNull();
  });

  it.each([
    [403, /permission audit:activity-report:read n'est pas attribuée/],
    [422, /trop d'événements/],
    [429, /réessayez dans quelques secondes/],
    [503, /Aucun relevé partiel n'est affiché/],
    [400, /Période refusée/],
  ])("says why a %i refused the report", async (status, text) => {
    mount({ [`GET /reports/privileged-activity?${query}`]: { status, body: "detail from the server" } });
    fireEvent.click(screen.getByRole("button", { name: "Générer le relevé" }));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toMatch(text);
    expect(alert.textContent).not.toMatch(/detail from the server/);
  });

  it("refuses a period the server would refuse, without asking it", () => {
    const calls = mount({});
    fireEvent.change(screen.getByLabelText("Du (inclus)"), { target: { value: "2026-08-01" } });
    fireEvent.click(screen.getByRole("button", { name: "Générer le relevé" }));
    expect(screen.getByRole("alert").textContent).toMatch(/92 jours au plus/);
    // A reversed period. A future day is not even submitted: the fields' max is today.
    fireEvent.change(screen.getByLabelText("Du (inclus)"), { target: { value: "2026-12-03" } });
    fireEvent.change(screen.getByLabelText("Au (inclus)"), { target: { value: "2026-12-01" } });
    fireEvent.click(screen.getByRole("button", { name: "Générer le relevé" }));
    expect(screen.getByRole("alert").textContent).toMatch(/Période refusée/);
    expect(calls).toHaveLength(0);
  });

  it("is absent for a caller whose policies do not grant it, and says what it needs", () => {
    const calls = mount({}, capabilitiesFrom("ready", { "audit.activityReport": false }));
    expect(screen.queryByRole("button", { name: "Générer le relevé" })).toBeNull();
    expect(screen.getByText(/demande la permission audit:activity-report:read/)).toBeTruthy();
    expect(calls).toHaveLength(0);
  });
});

describe("periodOf", () => {
  it("covers both days, in UTC, and ends no later than a few seconds before now", () => {
    expect(periodOf("2026-11-01", "2026-11-30", now)).toEqual({ from: "2026-11-01T00:00:00Z", to: "2026-12-01T00:00:00Z" });
    expect(periodOf("2026-12-01", "2026-12-04", now)).toEqual({ from: "2026-12-01T00:00:00Z", to: "2026-12-04T11:59:55Z" });
    expect(periodOf("2026-09-03", "2026-12-03", now)).toEqual({ from: "2026-09-03T00:00:00Z", to: "2026-12-04T00:00:00Z" });
  });
  it("refuses an empty, reversed, future, malformed or over-long period", () => {
    expect(periodOf("2026-12-02", "2026-12-01", now)).toBe("invalid");
    expect(periodOf("2026-12-05", "2026-12-06", now)).toBe("invalid");
    expect(periodOf("", "2026-12-01", now)).toBe("invalid");
    expect(periodOf("2026-09-02", "2026-12-03", now)).toBe("tooLong");
  });
});
