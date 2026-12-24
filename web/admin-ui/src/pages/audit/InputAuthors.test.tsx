import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Api, VideoInputRun } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { fakeApi } from "../../test-helpers";
import { InputAuthors } from "./InputAuthors";
import { inputAuthorsCSV, readInputAuthors, validInputRun } from "./inputRuns";

const at = (second: number) => new Date(Date.UTC(2026, 11, 24, 10, 0, second)).toISOString();
const run = (first: number, last: number, second: number, over: Partial<VideoInputRun> = {}): VideoInputRun => ({
  actorUserId: "u-alice", actorKind: "requester", firstSequence: first, lastSequence: last, startedAt: at(second), endedAt: at(second + 1),
  inputCount: last - first + 1, keyCount: 1, pointerCount: last - first, ...over,
});
const admin = { actorUserId: "u-admin", actorKind: "administrator", takeoverRequestId: "tak_1", takeoverMode: "exclusive" } as const;
const path = "GET /sessions/sess_r/recording/video/authors?limit=100";
const names = { "GET /directory/users": { body: { users: [{ id: "u-alice", displayName: "Alice A." }, { id: "u-admin", displayName: "Bob B." }] } } };

const node = (api: Api, second: number) => (
  <SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}><InputAuthors sessionId="sess_r" at={new Date(at(second))} /></SignedInContext.Provider>
);
const region = () => screen.findByRole("region", { name: "Auteurs des saisies" });

function captureDownloads() {
  const files: { name: string; blob: Blob }[] = [];
  let blob: Blob;
  Object.assign(URL, { createObjectURL: (b: Blob) => { blob = b; return "blob:x"; }, revokeObjectURL: () => {} });
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) { files.push({ name: this.download, blob }); });
  return files;
}
const readBlob = (blob: Blob) => new Promise<string>((resolve) => {
  const reader = new FileReader();
  reader.onload = () => resolve(String(reader.result));
  reader.readAsText(blob);
});

afterEach(() => vi.restoreAllMocks());

describe("the authors of a recorded session's inputs (ADR-0206)", () => {
  it("names the author at the frame, and moves with it", async () => {
    const { api } = fakeApi({ ...names, [path]: { body: { runs: [run(1, 3, 10), run(4, 5, 20, admin), run(6, 6, 30)] } } });
    const view = render(node(api, 5));
    const box = await region();
    await waitFor(() => expect(box.textContent).toContain("Aucune saisie avant cette image."));
    expect(box.querySelector("[aria-current]")).toBeNull();
    view.rerender(node(api, 25));
    await waitFor(() => expect(box.textContent).toContain("Dernière saisie avant cette image : Bob B. (u-admin), administrateur, prise en main exclusive."));
    expect(box.querySelectorAll("[aria-current=time]")).toHaveLength(1);
    expect(box.querySelector("[aria-current=time]")?.textContent).toContain("2 entrées, dont 1 au clavier et 1 au pointeur");
    view.rerender(node(api, 30));
    expect(box.textContent).toContain("Dernière saisie avant cette image : Alice A. (u-alice), demandeur, hors prise en main.");
    expect(box.querySelectorAll("li")).toHaveLength(3);
  });

  it("keeps the identifier when the directory does not answer, and names OpenBastion for the key release", async () => {
    const { api } = fakeApi({ [path]: { body: { runs: [run(1, 1, 10, admin), run(2, 2, 11, { ...admin, actorKind: "system", actorUserId: "system:rdp-vnc-proxy", keyCount: 0, pointerCount: 0 })] } } });
    render(node(api, 10));
    const box = await region();
    await waitFor(() => expect(box.textContent).toContain("u-admin, administrateur"));
    expect(box.textContent).toContain("OpenBastion, relâchement des touches");
  });

  it("says the authors are unavailable, and names nobody, on a refusal or an attribution that cannot be", async () => {
    for (const answer of [{ status: 403, body: { message: "forbidden" } }, { body: { runs: [run(1, 1, 10, { actorKind: "administrator", actorUserId: "u-forged" })] } }]) {
      const { api } = fakeApi({ [path]: answer });
      const view = render(node(api, 10));
      expect(await screen.findByText(/auteurs des saisies de cette session ne sont pas disponibles/)).toBeTruthy();
      expect(document.body.textContent).not.toContain("u-forged");
      expect(screen.queryByText("Exporter les auteurs (CSV)")).toBeNull();
      view.unmount();
    }
  });

  it("does not name an author past the runs it read", async () => {
    const { api } = fakeApi({ "GET /sessions/sess_r/recording/video/authors": { body: { runs: [] } } });
    let page = 0;
    vi.spyOn(api, "request").mockImplementation(async (_method: string, url: string) => {
      if (url.startsWith("/directory/")) return { users: [] } as never;
      page += 1;
      return { runs: [run(page, page, page, page % 2 ? {} : admin)], nextCursor: `c${page}` } as never;
    });
    render(node(api, 50));
    const box = await region();
    await waitFor(() => expect(box.textContent).toContain("au-delà des plages affichées"));
    expect(box.querySelector("[aria-current]")).toBeNull();
    expect(box.textContent).toContain("seules les premières plages de saisie sont affichées");
    expect(page).toBe(10);
  });

  it("exports what it shows without reading it twice", async () => {
    const files = captureDownloads();
    const { api, calls } = fakeApi({ ...names, [path]: { body: { runs: [run(1, 3, 10), run(4, 5, 20, admin)] } } });
    render(node(api, 25));
    fireEvent.click(await screen.findByText("Exporter les auteurs (CSV)"));
    await waitFor(() => expect(files).toHaveLength(1));
    expect(files[0].name).toBe("input-authors-sess_r.csv");
    expect(await readBlob(files[0].blob)).toBe(inputAuthorsCSV("sess_r", [run(1, 3, 10), run(4, 5, 20, admin)]));
    expect(calls.filter((call) => call.path.includes("/video/authors"))).toHaveLength(1);
  });

  it("creates no file when the authors cannot be read in full", async () => {
    const files = captureDownloads();
    const { api } = fakeApi({});
    let page = 0;
    vi.spyOn(api, "request").mockImplementation(async (_method: string, url: string) => {
      if (url.startsWith("/directory/")) return { users: [] } as never;
      page += 1;
      if (page > 12) throw new Error("gone");
      const n = page > 10 ? page - 10 : page; // the export reads again from the start
      return { runs: [run(n, n, n)], nextCursor: `c${page}` } as never;
    });
    render(node(api, 5));
    fireEvent.click(await screen.findByText("Exporter les auteurs (CSV)"));
    expect((await screen.findByRole("alert")).textContent).toContain("aucun fichier n'a été créé");
    expect(files).toHaveLength(0);
  });
});

describe("an export past its bound", () => {
  it("creates no file rather than a part of one", async () => {
    const files = captureDownloads();
    const { api } = fakeApi({});
    const reads = vi.spyOn(api, "request").mockImplementation(async (_method: string, url: string) => {
      if (url.startsWith("/directory/")) return { users: [] } as never;
      const n = Number(new URLSearchParams(url.split("?")[1]).get("cursor") ?? "0") + 1;
      return { runs: [run(n, n, 1)], nextCursor: String(n) } as never;
    });
    render(node(api, 5));
    fireEvent.click(await screen.findByText("Exporter les auteurs (CSV)"));
    expect((await screen.findByRole("alert")).textContent).toContain("aucun fichier n'a été créé");
    expect(files).toHaveLength(0);
    expect(reads.mock.calls.filter(([, url]) => url.includes("/video/authors"))).toHaveLength(210);
  });
});

describe("reading the runs of a recording", () => {
  it("joins the two parts of a run the page cut, and no others", async () => {
    const { api } = fakeApi({
      [path]: { body: { runs: [run(1, 2, 1), run(3, 4, 3, admin)], nextCursor: "n1" } },
      "GET /sessions/sess_r/recording/video/authors?limit=100&cursor=n1": { body: { runs: [run(5, 7, 5, admin), run(8, 8, 9, { ...admin, takeoverRequestId: "tak_2" })] } },
    });
    const { runs, complete } = await readInputAuthors(api, "sess_r", 5);
    expect(complete).toBe(true);
    expect(runs.map((r) => [r.actorUserId, r.takeoverRequestId, r.firstSequence, r.lastSequence, r.inputCount, r.keyCount, r.pointerCount])).toEqual([
      ["u-alice", undefined, 1, 2, 2, 1, 1], ["u-admin", "tak_1", 3, 7, 5, 2, 3], ["u-admin", "tak_2", 8, 8, 1, 1, 0],
    ]);
    expect([runs[1].startedAt, runs[1].endedAt]).toEqual([at(3), at(6)]);
    expect((await readInputAuthors(api, "sess_r", 1)).complete).toBe(false);
  });

  it("refuses a run that cannot be", () => {
    expect(validInputRun(run(1, 2, 1), 0)).toBe(true);
    expect(validInputRun(run(1, 2, 1, admin), 0)).toBe(true);
    for (const bad of [
      { actorUserId: "" }, { actorKind: "operator" as never }, { actorKind: "administrator" as const }, { takeoverMode: "shared" as const }, { takeoverRequestId: "tak_1" },
      { firstSequence: 0 }, { lastSequence: 0 }, { inputCount: 0 }, { keyCount: 9 }, { pointerCount: -1 }, { startedAt: "never" }, { endedAt: "never" },
    ]) expect(validInputRun(run(1, 2, 1, bad), 0), JSON.stringify(bad)).toBe(false);
    expect(validInputRun(run(2, 3, 1), 2)).toBe(false);
  });

  it("writes a cell a spreadsheet would run as text", () => {
    const csv = inputAuthorsCSV("sess_r", [run(1, 2, 1, { ...admin, actorUserId: '=HYPERLINK("http://x")' })]);
    expect(csv).toBe(
      '"session_id","first_sequence","last_sequence","started_at","ended_at","actor_kind","actor_user_id","takeover_mode","takeover_request_id","input_count","key_count","pointer_count"\r\n' +
      `"sess_r","1","2","${at(1)}","${at(2)}","administrator","'=HYPERLINK(""http://x"")","exclusive","tak_1","2","1","1"\r\n`,
    );
    for (const start of ["+", "-", "@", "\t", "\r"]) expect(inputAuthorsCSV("s", [run(1, 1, 1, { actorUserId: `${start}x` })])).toContain(`"'${start}x"`);
  });
});
