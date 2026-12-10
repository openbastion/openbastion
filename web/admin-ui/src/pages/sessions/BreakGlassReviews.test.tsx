import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { CapabilitiesContext, capabilitiesFrom, capabilityNames } from "../../shared/capabilities";
import { SignedInContext } from "../../shared/session";
import { fakeApi, fakeToken } from "../../test-helpers";
import { App } from "../../app/App";
import { BreakGlassReviews, reviewNoteProblem } from "./BreakGlassReviews";
import { Sessions } from "./Sessions";

// ADR-0193 §6: the queue of the break-glass sessions the caller may review, and the review form.
// The Session Broker decides every review (third person, policy, once, after the end); these
// tests prove what the page shows and what it sends, never what the server allows.

const due = (over: Record<string, unknown> = {}) => ({
  id: "sess_bg1", status: "terminated", protocol: "ssh", requestedBy: "user_alice", privilegedAccountId: "acc_db",
  justification: "incident 42", breakGlass: true, expiresAt: "2030-01-01T00:00:00Z", decidedBy: "user_bob",
  breakGlassReview: { owed: true }, ...over,
});
const pageOf = (items: unknown[], extra: Record<string, unknown> = {}) => ({ items, page: 1, pageSize: 20, totalItems: items.length, ...extra });
const queue = "GET /sessions?status=breakglass_review";

function none(): Record<string, boolean> {
  return Object.fromEntries(capabilityNames.map((name) => [name, false]));
}

function as(sub: string, api: Api, node = <BreakGlassReviews />, granted: Record<string, boolean> = {}) {
  const who = { sub, username: sub, roles: ["ops"], exp: 9999999999 };
  return render(
    <SignedInContext.Provider value={{ api, who, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { ...none(), ...granted })}>{node}</CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
}

async function openForm() {
  fireEvent.click(await screen.findByRole("button", { name: "Revoir l'accès d'urgence sess_bg1" }));
  return screen.findByRole("form", { name: "Revue de l'accès d'urgence sess_bg1" });
}

describe("BreakGlassReviews — the queue", () => {
  it("reads the review queue and shows who asked, who approved, and the account", async () => {
    const { api, calls } = fakeApi({ [queue]: { body: pageOf([due(), due({ id: "sess_bg2", decidedBy: undefined })]) } });
    as("user_carol", api);
    expect(await screen.findByRole("button", { name: "Revoir l'accès d'urgence sess_bg1" })).toBeTruthy();
    const rows = screen.getAllByRole("row");
    expect(within(rows[1]).getByText("user_alice")).toBeTruthy();
    expect(within(rows[1]).getByText("user_bob")).toBeTruthy();
    expect(within(rows[1]).getByText("acc_db")).toBeTruthy();
    // Granted under BREAKGLASS_APPROVAL=disabled: nobody approved, and the page says so.
    expect(within(rows[2]).getByText("personne (accordé sans approbation)")).toBeTruthy();
    expect(calls.filter((c) => c.method === "GET").map((c) => c.path)).toEqual(["/sessions?status=breakglass_review"]);
  });

  it("says when nothing is due", async () => {
    const { api } = fakeApi({ [queue]: { body: pageOf([]) } });
    as("user_carol", api);
    expect(await screen.findByText("Aucune revue d'urgence ne vous attend.")).toBeTruthy();
  });

  it("shows no list, and says why, when the Broker cannot vouch for it", async () => {
    const { api } = fakeApi({ [queue]: { status: 503, body: "unavailable" } });
    as("user_carol", api);
    expect(await screen.findByText(/le service ne peut pas en garantir la liste complète/)).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("refuses a page that is not one: no list rather than a wrong one", async () => {
    const { api } = fakeApi({ [queue]: { body: { items: [{ id: 7 }] } } });
    as("user_carol", api);
    expect(await screen.findByText("Les revues dues n'ont pas pu être chargées.")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("says the list was cut", async () => {
    const { api } = fakeApi({ [queue]: { body: pageOf([due()], { truncated: true }) } });
    as("user_carol", api);
    expect(await screen.findByText(/au-delà des 100 lues/)).toBeTruthy();
  });

  it("offers no review to the requester or the approver, should one ever be listed", async () => {
    for (const sub of ["user_alice", "user_bob"]) {
      const { api } = fakeApi({ [queue]: { body: pageOf([due()]) } });
      const { unmount } = as(sub, api);
      expect(await screen.findByText("Vous avez demandé ou approuvé cet accès : une troisième personne doit le revoir.")).toBeTruthy();
      expect(screen.queryByRole("button", { name: "Revoir l'accès d'urgence sess_bg1" })).toBeNull();
      unmount();
    }
  });
});

describe("BreakGlassReviews — the form", () => {
  it("has no conclusion chosen in advance, and sends nothing without a conclusion and a note", async () => {
    const { api, calls } = fakeApi({ [queue]: { body: pageOf([due()]) } });
    as("user_carol", api);
    const form = await openForm();
    expect((within(form).getByLabelText(/Conclusion/) as HTMLSelectElement).value).toBe("");
    fireEvent.click(within(form).getByRole("button", { name: "Enregistrer la revue" }));
    expect(await within(form).findByText("Choisissez une conclusion.")).toBeTruthy();
    expect(within(form).getByText("Écrivez une note.")).toBeTruthy();
    expect(calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("refuses a note over 256 bytes counted in UTF-8, and one with a control character", async () => {
    const { api, calls } = fakeApi({ [queue]: { body: pageOf([due()]) } });
    as("user_carol", api);
    const form = await openForm();
    fireEvent.change(within(form).getByLabelText(/Conclusion/), { target: { value: "justified" } });
    // 129 characters, 258 bytes: a count in characters would let it through.
    fireEvent.change(within(form).getByLabelText(/Note/), { target: { value: "é".repeat(129) } });
    fireEvent.click(within(form).getByRole("button", { name: "Enregistrer la revue" }));
    expect(await within(form).findByText("La note dépasse 256 octets.")).toBeTruthy();
    fireEvent.change(within(form).getByLabelText(/Note/), { target: { value: "vu\nok" } });
    expect(await within(form).findByText("La note tient sur une ligne, sans caractère de contrôle.")).toBeTruthy();
    fireEvent.click(within(form).getByRole("button", { name: "Enregistrer la revue" }));
    expect(calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("sends the conclusion and the note, nothing else, then reads the queue again", async () => {
    const { api, calls } = fakeApi({
      [queue]: { body: pageOf([due()]) },
      "POST /sessions/sess_bg1/review": { body: due({ breakGlassReview: { owed: true, reviewedBy: "user_carol", outcome: "unjustified" } }) },
    });
    as("user_carol", api);
    const form = await openForm();
    fireEvent.change(within(form).getByLabelText(/Conclusion/), { target: { value: "unjustified" } });
    fireEvent.change(within(form).getByLabelText(/Note/), { target: { value: "enregistrement relu : hors du périmètre demandé" } });
    fireEvent.click(within(form).getByRole("button", { name: "Enregistrer la revue" }));
    expect(await screen.findByText("Revue enregistrée : l'accès d'urgence sess_bg1 est déclaré non justifié.")).toBeTruthy();
    const posts = calls.filter((c) => c.method === "POST");
    expect(posts).toHaveLength(1);
    expect(posts[0].path).toBe("/sessions/sess_bg1/review");
    // The reviewer is the verified token's (the Gateway states it): the body names nobody.
    expect(posts[0].body).toEqual({ outcome: "unjustified", note: "enregistrement relu : hors du périmètre demandé" });
    await waitFor(() => expect(calls.filter((c) => c.method === "GET" && c.path === "/sessions?status=breakglass_review")).toHaveLength(2));
  });

  it("on a 409, closes the form, says the review is no longer due, and reads the queue again", async () => {
    const { api, calls } = fakeApi({
      [queue]: { body: pageOf([due()]) },
      "POST /sessions/sess_bg1/review": { status: 409, body: "already reviewed" },
    });
    as("user_carol", api);
    const form = await openForm();
    fireEvent.change(within(form).getByLabelText(/Conclusion/), { target: { value: "justified" } });
    fireEvent.change(within(form).getByLabelText(/Note/), { target: { value: "ok" } });
    fireEvent.click(within(form).getByRole("button", { name: "Enregistrer la revue" }));
    expect(await screen.findByText(/n'attend plus de revue : une autre personne l'a peut-être faite/)).toBeTruthy();
    expect(screen.queryByRole("form", { name: "Revue de l'accès d'urgence sess_bg1" })).toBeNull();
    await waitFor(() => expect(calls.filter((c) => c.method === "GET" && c.path === "/sessions?status=breakglass_review")).toHaveLength(2));
  });

  it("keeps the form open and shows the refusal on a 403", async () => {
    const { api } = fakeApi({
      [queue]: { body: pageOf([due()]) },
      "POST /sessions/sess_bg1/review": { status: 403, body: "forbidden" },
    });
    as("user_carol", api);
    const form = await openForm();
    fireEvent.change(within(form).getByLabelText(/Conclusion/), { target: { value: "justified" } });
    fireEvent.change(within(form).getByLabelText(/Note/), { target: { value: "ok" } });
    fireEvent.click(within(form).getByRole("button", { name: "Enregistrer la revue" }));
    expect(await within(form).findByText(/^403/)).toBeTruthy();
  });
});

describe("reviewNoteProblem — the Broker's rule, checked before the round trip", () => {
  it("counts bytes, not characters, and refuses C0, DEL and C1", () => {
    expect(reviewNoteProblem("")).toBe("empty");
    expect(reviewNoteProblem("a".repeat(256))).toBeUndefined();
    expect(reviewNoteProblem("a".repeat(257))).toBe("tooLong");
    expect(reviewNoteProblem("é".repeat(128))).toBeUndefined();
    expect(reviewNoteProblem("é".repeat(128) + "a")).toBe("tooLong");
    expect(reviewNoteProblem("a\tb")).toBe("control");
    expect(reviewNoteProblem("a\u007fb")).toBe("control");
    expect(reviewNoteProblem("a\u0085b")).toBe("control");
    expect(reviewNoteProblem("café, vérifié")).toBeUndefined();
  });
});

describe("Sessions — the review tab", () => {
  const pending = { "GET /sessions?status=pending_approval": { body: pageOf([]) } };

  it("is absent for a caller without a review policy, and reads no queue", async () => {
    const { api, calls } = fakeApi({ ...pending, [queue]: { body: pageOf([due()]) } });
    as("user_carol", api, <Sessions />);
    expect(await screen.findByRole("tab", { name: /Alertes de session/ })).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "Revues d'urgence" })).toBeNull();
    expect(calls.some((c) => c.path === "/sessions?status=breakglass_review")).toBe(false);
  });

  it("opens the queue for a caller who holds one", async () => {
    const { api } = fakeApi({ ...pending, [queue]: { body: pageOf([due()]) } });
    as("user_carol", api, <Sessions initialView="reviews" />, { "sessions.reviewBreakGlass": true });
    expect(await screen.findByRole("tab", { name: "Revues d'urgence" })).toBeTruthy();
    expect(await screen.findByRole("button", { name: "Revoir l'accès d'urgence sess_bg1" })).toBeTruthy();
  });

  it("falls back to the live view when the address names the reviews and the caller has no policy", async () => {
    const { api, calls } = fakeApi({ ...pending, [queue]: { body: pageOf([due()]) } });
    as("user_carol", api, <Sessions initialView="reviews" />);
    expect((await screen.findByRole("tab", { selected: true })).textContent).toContain("En direct");
    expect(screen.queryByRole("button", { name: "Revoir l'accès d'urgence sess_bg1" })).toBeNull();
    expect(calls.some((c) => c.path === "/sessions?status=breakglass_review")).toBe(false);
  });
});

describe("the review address (ADR-0137)", () => {
  async function openAt(entry: string, granted: Record<string, boolean>) {
    const { api } = fakeApi({
      "POST /auth/login": { body: { accessToken: fakeToken("carol", ["ops"]), expiresIn: 3600 } },
      "GET /auth/me/capabilities": { body: { capabilities: { ...none(), ...granted } } },
      "GET /sessions?status=pending_approval": { body: pageOf([]) },
      [queue]: { body: pageOf([due()]) },
    });
    render(<App api={api} initialEntries={[entry]} location={{ pathname: "/ui/", search: "" } as Location} navigate={vi.fn()} />);
    fireEvent.change(await screen.findByLabelText("Utilisateur"), { target: { value: "carol" } });
    fireEvent.click(screen.getByText("Continuer"));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
    fireEvent.click(screen.getByText("Se connecter"));
  }

  it("answers /sessions/reviews with a 403 naming the capability for a caller without it", async () => {
    window.localStorage.clear();
    await openAt("/sessions/reviews", { "sessions.create": true });
    expect(await screen.findByText("Accès refusé")).toBeTruthy();
    expect(screen.getByText(/sessions\.reviewBreakGlass/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Revoir l'accès d'urgence sess_bg1" })).toBeNull();
    // While the capabilities load, a page stays visible (ADR-0131) and may ask once: the Broker
    // answers an empty list, and writes nothing, to a caller with no review policy (ADR-0193 §6).
    // What the page must not do is show a queue once the capabilities say no.
  });

  it("opens the queue at /sessions/reviews for a caller with it", async () => {
    window.localStorage.clear();
    await openAt("/sessions/reviews", { "sessions.reviewBreakGlass": true });
    expect(await screen.findByRole("button", { name: "Revoir l'accès d'urgence sess_bg1" })).toBeTruthy();
  });
});
