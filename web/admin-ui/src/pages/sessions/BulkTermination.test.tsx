import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api, Session } from "../../shared/api";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { SignedInContext } from "../../shared/session";
import { ActiveSessions } from "./ActiveSessions";
import { readResults, validReason } from "./BulkTermination";

const reason = "INC-42 : compte compromis";
const session = (id: string, over: Partial<Session> = {}): Session => ({
  id, status: "active", protocol: "ssh", requestedBy: "alice", privilegedAccountId: "acc_a", justification: "maintenance", breakGlass: false,
  createdAt: "2026-12-23T10:00:00Z", expiresAt: "2026-12-23T11:00:00Z", ...over,
} as Session);
const pageOf = [session("s1"), session("s2", { privilegedAccountId: "acc_b", breakGlass: true }), session("s3")];

type Reply = { status?: number; body: unknown; headers?: Record<string, string> };

// A server whose list and whose answers to a batch change from one call to the next.
function server({ pages = [pageOf], next = "", batches = [] }: { pages?: Session[][]; next?: string; batches?: Reply[] }) {
  const searches: URLSearchParams[] = [];
  const sent: { sessionIds: string[]; reason: string }[] = [];
  const api = new Api(async (input, init) => {
    const url = new URL(input, "http://localhost");
    if (url.pathname === "/sessions/search") {
      const sessions = pages[Math.min(searches.length, pages.length - 1)];
      searches.push(url.searchParams);
      return new Response(JSON.stringify({ sessions, next }));
    }
    if (url.pathname === "/sessions/terminate" && init?.method === "POST") {
      const reply = batches[sent.length];
      sent.push(JSON.parse(String(init.body)));
      if (!reply) throw new TypeError("network down");
      return new Response(typeof reply.body === "string" ? reply.body : JSON.stringify(reply.body), { status: reply.status ?? 200, headers: reply.headers });
    }
    return new Response("not found", { status: 404 });
  });
  return { api, searches, sent };
}

const answer = (outcomes: Record<string, string>): Reply => ({
  body: { batchId: "batch_1", results: Object.entries(outcomes).map(([sessionId, outcome]) => ({ sessionId, outcome })) },
});

function show(api: Api, { may = true, sub = "bob" } = {}) {
  render(
    <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { "sessions.terminate": may })}>
      <SignedInContext.Provider value={{ api, who: { sub, username: sub, roles: [], exp: 0 }, signOut: () => undefined }}>
        <ActiveSessions />
      </SignedInContext.Provider>
    </CapabilitiesContext.Provider>,
  );
}

const box = (id: string) => screen.getByRole("checkbox", { name: `Sélectionner la session ${id}` }) as HTMLInputElement;
const pageBox = () => screen.getByRole("checkbox", { name: "Sélectionner toutes les sessions de cette page" }) as HTMLInputElement;
const openButton = () => screen.getByRole("button", { name: /^Terminer la sélection/ }) as HTMLButtonElement;
const confirmButton = () => within(screen.getByRole("alertdialog")).getByRole("button", { name: /^Terminer \d+ session/ }) as HTMLButtonElement;

async function confirmFor(ids: string[], why = reason) {
  await screen.findByText("s1");
  for (const id of ids) fireEvent.click(box(id));
  fireEvent.click(openButton());
  fireEvent.change(screen.getByLabelText(/Motif/), { target: { value: why } });
  fireEvent.click(confirmButton());
}

describe("Ending several active sessions (ADR-0224)", () => {
  it("says what is about to be cut, sends what was ticked with the reason, and gives one result per session", async () => {
    const { api, sent, searches } = server({ pages: [pageOf, [pageOf[1], pageOf[2]]], batches: [answer({ s1: "terminated", s2: "forbidden", s3: "unavailable" })] });
    show(api);
    await screen.findByText("s1");
    expect(openButton().disabled).toBe(true);
    fireEvent.click(pageBox());
    fireEvent.click(openButton());
    const dialog = screen.getByRole("alertdialog");
    expect(dialog.textContent).toContain("Terminer 3 session(s) ?");
    expect(dialog.textContent).toContain("acc_a (2), acc_b (1)");
    expect(dialog.textContent).toContain("Dont 1 session(s) break-glass");
    expect(dialog.textContent).toContain("n'y écrivez pas de secret");
    expect(confirmButton().disabled).toBe(true);
    fireEvent.change(screen.getByLabelText(/Motif/), { target: { value: `  ${reason} ` } });
    fireEvent.click(confirmButton());

    const results = await screen.findByRole("region", { name: "Résultat de la terminaison" });
    expect(sent).toEqual([{ sessionIds: ["s1", "s2", "s3"], reason }]);
    expect(within(results).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      expect.stringMatching(/^Terminéeacc_as1$/), expect.stringMatching(/^Refuséeacc_bs2/), expect.stringMatching(/^Non confirméeacc_as3/),
    ]);
    expect(results.textContent).toContain("1 session(s) terminée(s) sur 3. 2 session(s) non terminée(s)");
    expect(screen.queryByRole("alertdialog")).toBeNull();
    // The list is read again; only what can be tried again stays ticked.
    await waitFor(() => expect(searches).toHaveLength(2));
    await waitFor(() => expect(box("s3").checked).toBe(true));
    expect(box("s2").checked).toBe(false);
    expect(document.activeElement?.textContent).toBe("Résultat de la terminaison");
    // The result of the last batch is not on screen while the next one is being confirmed.
    fireEvent.click(openButton());
    expect(screen.queryByText("Résultat de la terminaison")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Annuler" }));
    expect(searches).toHaveLength(2);
    fireEvent.click(screen.getByRole("button", { name: "Masquer le résultat" }));
    expect(screen.queryByRole("region", { name: "Résultat de la terminaison" })).toBeNull();
  });

  it("does not keep ticked a session that left the page", async () => {
    const { api, searches } = server({ pages: [pageOf, [pageOf[1]]], batches: [answer({ s1: "unavailable" })] });
    show(api);
    await confirmFor(["s1"]);
    await waitFor(() => expect(searches).toHaveLength(2));
    await screen.findByText("s2");
    expect(openButton().textContent).toBe("Terminer la sélection (0)");
  });

  it("counts a session whose web terminals are not confirmed closed as ended, and says so", async () => {
    const { api } = server({ batches: [answer({ s1: "revocation_pending", s2: "not_active" })] });
    show(api);
    await confirmFor(["s1", "s2"]);
    const results = await screen.findByRole("region", { name: "Résultat de la terminaison" });
    expect(results.textContent).toContain("1 session(s) terminée(s) sur 2.");
    expect(results.textContent).not.toContain("non terminée(s)");
    expect(results.textContent).toContain("La fermeture de ses terminaux web n'est pas confirmée.");
  });

  it("ticks this page alone, and forgets the selection with another page or another search", async () => {
    const { api, searches } = server({ next: "older" });
    show(api);
    await screen.findByText("s1");
    fireEvent.click(box("s1"));
    expect([pageBox().checked, pageBox().indeterminate]).toEqual([false, true]);
    fireEvent.click(pageBox());
    expect([pageBox().checked, pageBox().indeterminate, box("s3").checked]).toEqual([true, false, true]);
    fireEvent.click(screen.getByRole("button", { name: "Page suivante" }));
    await waitFor(() => expect(searches).toHaveLength(2));
    await screen.findByText("s1");
    expect(openButton().disabled).toBe(true);
    fireEvent.click(box("s1"));
    fireEvent.change(screen.getByLabelText("Recherche"), { target: { value: "INC" } });
    fireEvent.click(screen.getByRole("button", { name: "Rechercher" }));
    await waitFor(() => expect(searches).toHaveLength(3));
    await screen.findByText("s1");
    expect(box("s1").checked).toBe(false);
  });

  it("reads again the page the batch was on", async () => {
    const { api, searches } = server({ next: "older", batches: [answer({ s1: "terminated" })] });
    show(api);
    await screen.findByText("s1");
    fireEvent.click(screen.getByRole("button", { name: "Page suivante" }));
    await waitFor(() => expect(searches).toHaveLength(2));
    await confirmFor(["s1"]);
    await waitFor(() => expect(searches).toHaveLength(3));
    expect(searches[2].get("cursor")).toBe("older");
  });

  it("without the policy, opens the caller's own sessions alone", async () => {
    const { api } = server({ pages: [[session("s1", { requestedBy: "bob" }), session("s2")]] });
    show(api, { may: false });
    await screen.findByText("s1");
    expect([box("s1").disabled, box("s2").disabled]).toEqual([false, true]);
    fireEvent.click(pageBox());
    expect(openButton().textContent).toBe("Terminer la sélection (1)");
    expect(openButton().disabled).toBe(false);
  });

  it("without the policy and without a session of theirs, says what is missing", async () => {
    const { api } = server({});
    show(api, { may: false });
    await screen.findByText("s1");
    expect(pageBox().disabled).toBe(true);
    expect(openButton().getAttribute("data-capability-missing")).toBe("sessions.terminate");
  });

  it.each<[string, Reply | undefined]>([
    ["the network fails", undefined],
    ["the Gateway gives up", { status: 502, body: "upstream unavailable" }],
    ["the answer is not the one of this batch", answer({ s9: "terminated" })],
  ])("claims nothing when %s, and the same batch can be sent again", async (_name, reply) => {
    const { api, sent, searches } = server({ batches: reply ? [reply] : [] });
    show(api);
    await confirmFor(["s1"]);
    expect((await screen.findByRole("alert")).textContent).toContain("des sessions ont pu être coupées");
    expect(screen.queryByText("Résultat de la terminaison")).toBeNull();
    fireEvent.click(confirmButton());
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual(sent[0]);
    await waitFor(() => expect(confirmButton().disabled).toBe(false));
    // Leaving it there reads the list again: what is on screen may be over.
    expect(searches).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Annuler" }));
    await waitFor(() => expect(searches).toHaveLength(2));
    await waitFor(() => expect(box("s1").checked).toBe(true));
  });

  it("says that nothing was ended when the server refuses the batch, and how long to wait", async () => {
    const { api, searches } = server({ batches: [{ status: 429, body: "slow down", headers: { "Retry-After": "40" } }, { status: 400, body: "bad reason" }] });
    show(api);
    await confirmFor(["s1"]);
    expect((await screen.findByRole("alert")).textContent).toBe("Trop d'actions en peu de temps : cette demande n'a rien terminé. Réessayez dans 40 s.");
    await waitFor(() => expect(confirmButton().disabled).toBe(false));
    fireEvent.click(confirmButton());
    expect(await screen.findByText("Cette demande n'a rien terminé : 400 — bad reason")).toBeTruthy();
    await waitFor(() => expect((screen.getByRole("button", { name: "Annuler" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "Annuler" }));
    expect(searches).toHaveLength(1);
    expect(box("s1").checked).toBe(true);
  });

  it("holds the server's bounds on the reason", () => {
    expect(["dix lettre", "é".repeat(128)].map(validReason)).toEqual([true, true]);
    expect(["  neuf car.  ", "é".repeat(129), "incident\u0007 42 bis", ""].map(validReason)).toEqual([false, false, false, false]);
  });

  it("reads only an answer that gives a known outcome for each session, in order", () => {
    const asked = [session("s1"), session("s2")];
    const of = (...pairs: [string, string][]) => ({ batchId: "b", results: pairs.map(([sessionId, outcome]) => ({ sessionId, outcome })) });
    expect(readResults(of(["s1", "terminated"], ["s2", "not_found"]), asked)?.map((r) => r.outcome)).toEqual(["terminated", "not_found"]);
    for (const bad of [undefined, null, {}, { results: [null, null] }, of(["s1", "terminated"]), of(["s1", "terminated"], ["s2", "terminated"], ["s3", "terminated"]), of(["s2", "terminated"], ["s1", "terminated"]), of(["s1", "terminated"], ["s2", "maybe"])]) {
      expect(readResults(bad, asked)).toBeUndefined();
    }
  });
});
