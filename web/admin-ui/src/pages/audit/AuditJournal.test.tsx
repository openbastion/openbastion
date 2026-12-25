import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { Capabilities, CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { fakeApi } from "../../test-helpers";
import { AuditJournal, validEvent, validPage, windowOf } from "./AuditJournal";

const now = Date.parse("2026-12-23T12:00:00Z");
const event = {
  id: "evt_1", timestamp: "2026-12-23T09:10:00.123456Z", actor: "user_alice", action: "session.create",
  resourceType: "session", resourceId: "session_42", resourceWithheld: false, result: "success", emitter: "session-broker",
};
const refused = { ...event, id: "evt_2", actor: "", action: "auth.login_refused", resourceType: "login", resourceId: "", resourceWithheld: true, result: "failure", emitter: "authentication" };
const served = {
  page: 1, pageSize: 20, totalItems: 45, dateFrom: "2026-12-17T00:00:00Z", dateTo: "2026-12-23T12:00:01.5Z", asOf: "2026-12-23T12:00:01.5Z",
  items: [event, refused],
};
const first = "/audit/events?page=1&pageSize=20&dateFrom=2026-12-17T00%3A00%3A00Z";
const granted = capabilitiesFrom("ready", { "audit.journal": true });

function show(api: Api, caps: Capabilities = granted) {
  return render(
    <SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={caps}><AuditJournal now={() => now} /></CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
}
function mount(routes: Parameters<typeof fakeApi>[0], caps?: Capabilities) {
  const { api, calls } = fakeApi(routes);
  show(api, caps);
  return calls;
}
const search = () => fireEvent.click(screen.getByRole("button", { name: "Rechercher" }));

describe("audit journal (ADR-0212)", () => {
  it("reads one page when it opens, ended by the server's clock, and shows the real events", async () => {
    const calls = mount({ [`GET ${first}`]: { body: served } });
    const rows = within(await screen.findByRole("table")).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(rows[1].textContent).toContain("2026-12-23 09:10:00");
    expect(rows[1].textContent).toContain("user_alice");
    expect(rows[1].textContent).toContain("session_42");
    expect(rows[1].textContent).toContain("succès");
    expect(rows[2].textContent).toContain("système");
    expect(rows[2].textContent).toContain("non montrée");
    expect(rows[2].textContent).toContain("échec");
    expect(calls.map((c) => c.path)).toEqual([first]);
  });

  it("asks for the next page in the window the first answer closed, with the filters of the page shown", async () => {
    const filtered = `${first}&actor=user_alice&action=session.create`;
    const next = "/audit/events?page=2&pageSize=20&dateFrom=2026-12-17T00%3A00%3A00Z&dateTo=2026-12-23T12%3A00%3A01.5Z&actor=user_alice&action=session.create";
    const calls = mount({ [`GET ${first}`]: { body: served }, [`GET ${filtered}`]: { body: served }, [`GET ${next}`]: { body: { ...served, page: 2 } } });
    await screen.findByRole("table");
    fireEvent.change(screen.getByLabelText("Action"), { target: { value: " session.create " } });
    fireEvent.change(screen.getByLabelText("Acteur"), { target: { value: "user_alice" } });
    search();
    await screen.findByRole("table");
    // Typed but not searched: paging must not pick it up.
    fireEvent.change(screen.getByLabelText("Acteur"), { target: { value: "user_bob" } });
    fireEvent.click(screen.getByRole("button", { name: "Page 2" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Page 2" }).getAttribute("aria-current")).toBe("page"));
    expect(calls.map((c) => c.path)).toEqual([first, filtered, next]);
  });

  it("reads one event, with its signature, only when it is opened", async () => {
    const calls = mount({ [`GET ${first}`]: { body: served }, "GET /audit/events/evt_1": { body: { ...event, signature: "c2lnbmF0dXJl" } } });
    fireEvent.click(await screen.findByRole("button", { name: "Détails de l’événement evt_1" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText("c2lnbmF0dXJl")).toBeTruthy();
    expect(within(dialog).getByText("session-broker")).toBeTruthy();
    expect(within(dialog).getByText(/pas un verdict d’intégrité/)).toBeTruthy();
    expect(calls.map((c) => c.path)).toEqual([first, "/audit/events/evt_1"]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Fermer" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("shows the reason and the batch of a grouped termination (ADR-0224)", async () => {
    const ended = { ...event, action: "session.terminate", signature: "c2ln", terminationReason: "INC-42 : compte compromis", terminationBatchId: "batch_7" };
    mount({ [`GET ${first}`]: { body: served }, "GET /audit/events/evt_1": { body: ended } });
    fireEvent.click(await screen.findByRole("button", { name: "Détails de l’événement evt_1" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText("INC-42 : compte compromis")).toBeTruthy();
    expect(within(dialog).getByText("batch_7")).toBeTruthy();
    expect(validEvent({ ...ended, terminationReason: { html: "x" } })).toBe(false);
  });

  it("shows who opened a session for somebody else, and for whom (ADR-0207)", async () => {
    const opened = { ...event, signature: "c2ln", requestedBy: "u-admin", onBehalfOf: "u-dylan" };
    mount({ [`GET ${first}`]: { body: served }, "GET /audit/events/evt_1": { body: opened } });
    fireEvent.click(await screen.findByRole("button", { name: "Détails de l’événement evt_1" }));
    const dialog = await screen.findByRole("dialog");
    expect((await within(dialog).findByText("Ouverte par")).nextElementSibling?.textContent).toBe("u-admin");
    expect(within(dialog).getByText("Pour").nextElementSibling?.textContent).toBe("u-dylan");
    expect(validEvent({ ...opened, onBehalfOf: ["u-dylan"] })).toBe(false);
  });

  it("does not show another event than the one opened, nor one without its signature", async () => {
    for (const body of [{ ...event, id: "evt_9", signature: "c2ln" }, event]) {
      const { api } = fakeApi({ [`GET ${first}`]: { body: served }, "GET /audit/events/evt_1": { body } });
      const { unmount } = show(api);
      fireEvent.click(await screen.findByRole("button", { name: "Détails de l’événement evt_1" }));
      const dialog = await screen.findByRole("dialog");
      expect((await within(dialog).findByRole("alert")).textContent).toMatch(/n’a pas pu être lu/);
      expect(within(dialog).queryByText("session-broker")).toBeNull();
      unmount();
    }
  });

  it("sends nothing for those without the permission, nor before the answer on permissions", () => {
    expect(mount({}, capabilitiesFrom("ready", { "audit.activityReport": true }))).toHaveLength(0);
    expect(screen.getByText(/audit:journal:read/)).toBeTruthy();
    expect(mount({}, capabilitiesFrom("loading"))).toHaveLength(0);
  });

  it("lets the server decide when the permissions could not be read", async () => {
    const calls = mount({ [`GET ${first}`]: { status: 403, body: "forbidden" } }, capabilitiesFrom("unavailable"));
    expect((await screen.findByRole("alert")).textContent).toMatch(/Vos politiques n’ouvrent pas/);
    expect(calls).toHaveLength(1);
  });

  it("shows a refusal and no event, and never keeps the previous page under it", async () => {
    for (const [status, text] of [[400, /refusé cette recherche/], [403, /n’ouvrent pas/], [429, /dans quelques secondes/], [503, /pas un verdict de falsification/], [500, /rien n’est affiché/]] as const) {
      const routes: Parameters<typeof fakeApi>[0] = { [`GET ${first}`]: { body: served } };
      const { api } = fakeApi(routes);
      const { unmount } = show(api);
      await screen.findByRole("table");
      routes[`GET ${first}`] = { status, body: "no" };
      search();
      expect((await screen.findByRole("alert")).textContent).toMatch(text);
      expect(screen.queryByRole("table")).toBeNull();
      expect(screen.queryByRole("navigation")).toBeNull();
      unmount();
    }
  });

  it("says how long to wait when the server says it", async () => {
    show(new Api(async () => new Response("busy", { status: 429, headers: { "Retry-After": "5" } })));
    expect((await screen.findByRole("alert")).textContent).toMatch(/dans 5 s/);
  });

  it("says an empty period is empty", async () => {
    mount({ [`GET ${first}`]: { body: { ...served, totalItems: 0, items: [] } } });
    expect(await screen.findByText("Aucun événement ne correspond sur cette période.")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("asks nothing for a period the server would refuse", async () => {
    const calls = mount({ [`GET ${first}`]: { body: served } });
    await screen.findByRole("table");
    for (const [from, text] of [["2026-11-01", /31 jours/], ["2026-12-24", /Période invalide/]] as const) {
      fireEvent.change(screen.getByLabelText("Du"), { target: { value: from } });
      fireEvent.submit(screen.getByRole("form", { name: "Filtres du journal d’audit" }));
      expect(screen.getByRole("alert").textContent).toMatch(text);
      expect(screen.queryByRole("table")).toBeNull();
    }
    expect(calls).toHaveLength(1);
  });

  it("ignores an answer that arrives after a newer search", async () => {
    const answers: ((r: Response) => void)[] = [];
    show(new Api(() => new Promise((resolve) => { answers.push(resolve); })));
    await waitFor(() => expect(answers).toHaveLength(1));
    fireEvent.submit(screen.getByRole("form", { name: "Filtres du journal d’audit" }));
    await waitFor(() => expect(answers).toHaveLength(2));
    answers[1](new Response(JSON.stringify({ ...served, totalItems: 1, items: [refused] })));
    await screen.findByText("auth.login_refused");
    answers[0](new Response(JSON.stringify(served)));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByText("session.create")).toBeNull();
    expect(screen.getByText("auth.login_refused")).toBeTruthy();
  });

  it("refuses an answer that is not a page of the journal", async () => {
    mount({ [`GET ${first}`]: { body: { ...served, items: [event, { ...event, id: "evt_3", result: "maybe" }] } } });
    expect((await screen.findByRole("alert")).textContent).toMatch(/rien n’est affiché/);
    expect(screen.queryByRole("table")).toBeNull();
    expect(validPage(served, 1)).toBe(true);
    for (const bad of [null, { ...served, page: 2 }, { ...served, pageSize: 50 }, { ...served, totalItems: 1 }, { ...served, totalItems: -1 },
      { ...served, dateFrom: "x" }, { ...served, dateTo: undefined }, { ...served, asOf: "" }, { ...served, items: null },
      { ...served, items: [event, { ...event, result: "maybe" }] }, { ...served, items: Array(21).fill(event) }]) {
      expect(validPage(bad, 1)).toBe(false);
    }
    for (const bad of [null, { ...event, id: "" }, { ...event, timestamp: "x" }, { ...event, actor: undefined }, { ...event, resourceWithheld: "no" }]) {
      expect(validEvent(bad)).toBe(false);
    }
  });

  it("closes a past window at midnight UTC and bounds it to 31 days", () => {
    expect(windowOf("2026-12-01", "2026-12-22", now)).toEqual({ dateFrom: "2026-12-01T00:00:00Z", dateTo: "2026-12-23T00:00:00Z" });
    expect(windowOf("2026-11-23", "2026-12-23", now)).toEqual({ dateFrom: "2026-11-23T00:00:00Z" });
    expect(windowOf("2026-11-22", "2026-12-22", now)).toEqual({ dateFrom: "2026-11-22T00:00:00Z", dateTo: "2026-12-23T00:00:00Z" });
    expect(windowOf("2026-11-22", "2026-12-23", now)).toBe("tooLong");
    expect(windowOf("2026-12-22", "2026-12-21", now)).toBe("invalid");
    expect(windowOf("2026-12-24", "2026-12-24", now)).toBe("invalid");
    expect(windowOf("", "2026-12-21", now)).toBe("invalid");
  });
});
