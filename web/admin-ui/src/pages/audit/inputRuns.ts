import { Api, VideoInputRun, VideoInputRunPage } from "../../shared/api";

// Who typed and pointed in a recorded session (ADR-0206), as the Video Recorder tells it: runs of
// consecutive inputs, never two authors in one. Every page read is an audit event in the reader's name.

const PAGE_SIZE = 100;
// A replay shows the first runs; an export has them all or is not made.
export const SHOWN_PAGES = 10;
export const EXPORTED_PAGES = 200;

const count = (value: unknown): value is number => typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
const text = (value: unknown, max: number): value is string => typeof value === "string" && value.length > 0 && value.length <= max;

export function validInputRun(run: VideoInputRun, after: number): boolean {
  if (!run || !text(run.actorUserId, 256) || !count(run.firstSequence) || !count(run.lastSequence) || run.firstSequence <= after || run.lastSequence < run.firstSequence ||
      !count(run.inputCount) || run.inputCount < 1 || !count(run.keyCount) || !count(run.pointerCount) || run.keyCount + run.pointerCount > run.inputCount ||
      !Number.isFinite(Date.parse(run.startedAt)) || !Number.isFinite(Date.parse(run.endedAt))) return false;
  const takeover = text(run.takeoverRequestId, 128) && (run.takeoverMode === "shared" || run.takeoverMode === "exclusive");
  const alone = run.takeoverRequestId === undefined && run.takeoverMode === undefined;
  return run.actorKind === "requester" ? takeover || alone : (run.actorKind === "administrator" || run.actorKind === "system") && takeover;
}

const sameAuthor = (a: VideoInputRun, b: VideoInputRun) =>
  a.actorUserId === b.actorUserId && a.actorKind === b.actorKind && a.takeoverRequestId === b.takeoverRequestId && a.takeoverMode === b.takeoverMode;

export async function readInputAuthors(api: Api, sessionId: string, maxPages: number): Promise<{ runs: VideoInputRun[]; complete: boolean }> {
  const runs: VideoInputRun[] = [];
  let cursor = "";
  for (let page = 0; page < maxPages; page++) {
    const query = new URLSearchParams({ limit: String(PAGE_SIZE) });
    if (cursor) query.set("cursor", cursor);
    const result = await api.request<VideoInputRunPage>("GET", `/sessions/${encodeURIComponent(sessionId)}/recording/video/authors?${query.toString()}`);
    if (!result || !Array.isArray(result.runs) || result.runs.length > PAGE_SIZE || (result.nextCursor !== undefined && (!text(result.nextCursor, 1024) || result.runs.length === 0))) {
      throw new Error("invalid video authors page");
    }
    for (const run of result.runs) {
      const last = runs[runs.length - 1];
      if (!validInputRun(run, last?.lastSequence ?? 0)) throw new Error("invalid video input run");
      if (last && sameAuthor(last, run)) {
        // The page cut this run; its two parts are one.
        runs[runs.length - 1] = {
          ...last, lastSequence: run.lastSequence, endedAt: run.endedAt,
          inputCount: last.inputCount + run.inputCount, keyCount: last.keyCount + run.keyCount, pointerCount: last.pointerCount + run.pointerCount,
        };
      } else {
        runs.push(run);
      }
    }
    if (!result.nextCursor) return { runs, complete: true };
    cursor = result.nextCursor;
  }
  return { runs, complete: false };
}

const COLUMNS = ["session_id", "first_sequence", "last_sequence", "started_at", "ended_at", "actor_kind", "actor_user_id", "takeover_mode", "takeover_request_id", "input_count", "key_count", "pointer_count"];

// A cell a spreadsheet would run as a formula is made text: an identifier is not ours to trust.
const cell = (value: string | number) => {
  const raw = String(value);
  return `"${(/^[=+\-@\t\r]/.test(raw) ? `'${raw}` : raw).replace(/"/g, '""')}"`;
};

export function inputAuthorsCSV(sessionId: string, runs: VideoInputRun[]): string {
  const rows = runs.map((run) => [
    sessionId, run.firstSequence, run.lastSequence, run.startedAt, run.endedAt, run.actorKind, run.actorUserId,
    run.takeoverMode ?? "", run.takeoverRequestId ?? "", run.inputCount, run.keyCount, run.pointerCount,
  ]);
  return [COLUMNS, ...rows].map((row) => row.map(cell).join(",") + "\r\n").join("");
}
