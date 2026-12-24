import { useEffect, useState } from "react";
import { Button } from "@openbastion/ui";
import { VideoInputRun } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { useDirectoryDisplayNames } from "../sessions/useDirectoryDisplayNames";
import { EXPORTED_PAGES, inputAuthorsCSV, readInputAuthors, SHOWN_PAGES } from "./inputRuns";
import { inputAuthorsListClass, replayEventsClass, replayEventsNoteClass } from "./replay-classes";

function download(name: string, content: string) {
  const url = URL.createObjectURL(new Blob([content], { type: "text/csv;charset=utf-8" }));
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = name;
  anchor.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

// Beside the replay, who was typing (ADR-0206): the author of the last input before the frame on
// screen, and every run of inputs of the session. On the target, nothing tells them apart.
export function InputAuthors({ sessionId, at }: { sessionId: string; at: Date }) {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  const [runs, setRuns] = useState<VideoInputRun[]>([]);
  const [state, setState] = useState<"loading" | "ready" | "truncated" | "unavailable">("loading");
  const [exporting, setExporting] = useState(false);
  const [exportFailed, setExportFailed] = useState(false);
  const name = useDirectoryDisplayNames(runs.filter((run) => run.actorKind !== "system").map((run) => run.actorUserId), sessionId);

  useEffect(() => {
    let current = true;
    setRuns([]);
    setState("loading");
    readInputAuthors(api, sessionId, SHOWN_PAGES).then(
      (read) => {
        if (!current) return;
        setRuns(read.runs);
        setState(read.complete ? "ready" : "truncated");
      },
      () => { if (current) setState("unavailable"); },
    );
    return () => { current = false; };
  }, [api, sessionId]);

  async function exportCSV() {
    setExporting(true);
    setExportFailed(false);
    try {
      const all = state === "ready" ? { runs, complete: true } : await readInputAuthors(api, sessionId, EXPORTED_PAGES);
      if (!all.complete) throw new Error("too many runs to export");
      download(`input-authors-${sessionId.replace(/[^A-Za-z0-9_-]/g, "_")}.csv`, inputAuthorsCSV(sessionId, all.runs));
    } catch {
      setExportFailed(true);
    } finally {
      setExporting(false);
    }
  }

  const who = (run: VideoInputRun) => {
    if (run.actorKind === "system") return t("replay.authors.system");
    const shown = name(run.actorUserId);
    const person = shown === run.actorUserId ? shown : `${shown} (${run.actorUserId})`;
    const kind = run.actorKind === "administrator" ? t("replay.authors.administrator") : t("replay.authors.requester");
    return `${person}, ${kind}`;
  };
  const mode = (run: VideoInputRun) =>
    run.takeoverMode === "shared" ? t("replay.authors.shared") : run.takeoverMode === "exclusive" ? t("replay.authors.exclusive") : t("replay.authors.noTakeover");
  const time = (value: string) => new Date(value).toLocaleTimeString(i18n.language);

  let last: VideoInputRun | undefined;
  for (const run of runs) {
    if (Date.parse(run.startedAt) > at.getTime()) break;
    last = run;
  }
  // Past the runs that were read, the last author is not known: say nothing rather than a wrong name.
  const unknown = state === "truncated" && last === runs[runs.length - 1] && last !== undefined && Date.parse(last.endedAt) < at.getTime();

  return (
    <section className={replayEventsClass} aria-label={t("replay.authors.title")}>
      <h3>{t("replay.authors.title")}</h3>
      {state === "loading" ? <p>{t("replay.authors.loading")}</p> : null}
      {state === "unavailable" ? <p role="note">{t("replay.authors.unavailable")}</p> : null}
      {state === "ready" && runs.length === 0 ? <p>{t("replay.authors.empty")}</p> : null}
      {state === "truncated" ? <p role="note">{t("replay.authors.truncated")}</p> : null}
      {runs.length > 0 ? (
        <>
          <p>{unknown ? t("replay.authors.lastUnknown") : last ? t("replay.authors.last", { who: who(last), mode: mode(last) }) : t("replay.authors.none")}</p>
          <Button disabled={exporting} onClick={() => void exportCSV()}>{t("replay.authors.export")}</Button>
          {exportFailed ? <p role="alert">{t("replay.authors.exportFailed")}</p> : null}
          {/* Hundreds of runs scroll in their own box, which the keyboard reaches. */}
          <ol className={inputAuthorsListClass} tabIndex={0} aria-label={t("replay.authors.list")}>
            {runs.map((run) => (
              <li key={run.firstSequence} aria-current={run === last && !unknown ? "time" : undefined}>
                <span>{who(run)} · {mode(run)}</span>
                <span>
                  {t("replay.authors.span", { from: time(run.startedAt), to: time(run.endedAt) })} · {t("replay.authors.counts", { inputs: run.inputCount, keys: run.keyCount, pointers: run.pointerCount })}
                </span>
              </li>
            ))}
          </ol>
          <p className={replayEventsNoteClass}>{t("replay.authors.note")}</p>
        </>
      ) : null}
    </section>
  );
}
