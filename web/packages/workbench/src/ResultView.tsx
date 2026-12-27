import { useState, type ReactNode } from "react";
import { Alert, Badge, Button, Checkbox, Dialog, DialogContent, DialogDescription, DialogTitle, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow, Textarea, formActionsClass, mutedTextClass, visuallyHiddenClass, type BadgeTone } from "@openbastion/ui";
import type { Result, State } from "./protocol";
import { updateCell, type Dialect, type Relation, type Value } from "./sql";
import type { WorkbenchText } from "./text";

export const codeClass = "m-0 p-2 max-h-[30vh] overflow-auto whitespace-pre-wrap [overflow-wrap:anywhere] border border-edge rounded-md bg-surface-subtle";

// What one page of the grid shows, and how much of a value: the whole is a click away.
const PAGE = 100;
export const CELL = 200;
export const cellClass = "max-w-[24rem] overflow-hidden text-ellipsis whitespace-nowrap text-left cursor-pointer bg-transparent border-0 p-0 text-fg [font:inherit]";

const tone: Record<State, BadgeTone> = { ok: "success", error: "danger", cancelled: "neutral", refused: "warning", unknown: "danger" };

/** The rows of one table, whose primary key tells them apart: what a cell needs to be changed. */
export interface Editable { relation: Relation; key: readonly string[] }

/** Where the database found the error, in the statement it was given. */
export function lineAndColumn(statement: string, position: number): [number, number] {
  // PostgreSQL counts characters, and a string counts UTF-16 units.
  const lines = [...statement].slice(0, position - 1).join("").split("\n");
  return [lines.length, [...lines[lines.length - 1]].length + 1];
}

/** What a click on a value opens, where it is not a cell of a table. */
export type Detail = (at: [number, number], onClose: () => void) => ReactNode;

export function ResultView({ statement, result, text, dialect, editable, detail, onRun }: { statement: string; result: Result; text: WorkbenchText; dialect: Dialect | null; editable: Editable | null; detail?: Detail; onRun: (statement: string) => void }) {
  const { failure } = result;
  const place = failure?.position ? lineAndColumn(statement, failure.position) : null;
  // PostgreSQL gives its plan as lines; SQL Server too, then what it reckons of each.
  const first = result.columns[0]?.name;
  const isPlan = first === "StmtText" || (first === "QUERY PLAN" && result.columns.length === 1);
  return (
    <div className="grid gap-3 min-w-0">
      <p role="status" className="flex flex-wrap items-center gap-2 m-0">
        <Badge tone={tone[result.state]}>{text.state[result.state]}</Badge>
        {result.tag ? <code>{result.tag}</code> : null}
        {result.columns.length > 0 ? <span>{text.rows(result.rows.length)}</span> : null}
        <span className={mutedTextClass}>{text.took(result.durationMs)}</span>
        {result.state === "error" && result.code ? <code>{result.code}</code> : null}
      </p>
      <details><summary>{text.statement}</summary><pre className={codeClass}><code>{statement}</code></pre></details>
      {result.state === "refused" ? <Alert tone="warning">{text.refused[result.code ?? ""] ?? text.refused.not_sent}</Alert> : null}
      {result.state === "unknown" ? <Alert tone="danger">{text.unknownHint}</Alert> : null}
      {failure ? (
        <Alert tone="danger">
          <p className="m-0 whitespace-pre-wrap">{failure.message}</p>
          {place ? <p className="m-0">{text.position(...place)}</p> : null}
          {failure.detail ? <p className="m-0 whitespace-pre-wrap">{text.detail} : {failure.detail}</p> : null}
          {failure.hint ? <p className="m-0 whitespace-pre-wrap">{text.hint} : {failure.hint}</p> : null}
        </Alert>
      ) : null}
      {result.truncated ? <Alert tone="warning">{text.truncated}</Alert> : null}
      {result.next ? <p className={`${mutedTextClass} m-0`}>{text.scanNext(result.next)}</p> : null}
      {result.notices.length > 0 ? <details open><summary>{text.notices}</summary><pre className={codeClass}>{result.notices.join("\n")}</pre></details> : null}
      {isPlan ? <pre className={codeClass} tabIndex={0} aria-label={text.explain}><code>{result.rows.map((r) => r[0] ?? "").join("\n")}</code></pre> : null}
      {result.columns.length > (isPlan ? 1 : 0) ? <Grid key={result.id} result={result} text={text} dialect={dialect} editable={editable} detail={detail} onRun={onRun} /> : null}
    </div>
  );
}

function Grid({ result, text, dialect, editable, detail, onRun }: { result: Result; text: WorkbenchText; dialect: Dialect | null; editable: Editable | null; detail?: Detail; onRun: (statement: string) => void }) {
  const [from, setFrom] = useState(0);
  const [cell, setCell] = useState<[number, number] | null>(null);
  const { columns, rows } = result;
  const shown = rows.slice(from, from + PAGE);
  return (
    <>
      <Table containerClassName="max-h-[50vh] overflow-auto">
        <TableCaption className={visuallyHiddenClass}>{text.grid}</TableCaption>
        <TableHeader>
          <TableRow>
            <TableHead>{text.rowNumber}</TableHead>
            {columns.map((c, i) => <TableHead key={i}>{c.name}<br /><span className={mutedTextClass}>{c.type}</span></TableHead>)}
          </TableRow>
        </TableHeader>
        <TableBody>
          {shown.map((row, r) => (
            <TableRow key={from + r}>
              <TableCell className={mutedTextClass}>{from + r + 1}</TableCell>
              {row.map((value, c) => (
                <TableCell key={c}>
                  <button type="button" className={detail ? `${cellClass} lg:max-w-[42rem]` : cellClass} onClick={() => setCell([from + r, c])}>
                    <span className={visuallyHiddenClass}>{text.cell(columns[c].name, from + r + 1)} : </span>
                    {value === null ? <em className={mutedTextClass}>NULL</em> : <>{value.slice(0, CELL)}{value.length > CELL || result.cut.has(`${from + r},${c}`) ? "…" : ""}</>}
                  </button>
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {rows.length > PAGE ? (
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="secondary" disabled={from === 0} onClick={() => setFrom(from - PAGE)}>{text.previous}</Button>
          <span role="status">{text.page(from + 1, Math.min(from + PAGE, rows.length), rows.length)}</span>
          <Button type="button" variant="secondary" disabled={from + PAGE >= rows.length} onClick={() => setFrom(from + PAGE)}>{text.next}</Button>
        </div>
      ) : null}
      {cell && detail ? detail(cell, () => setCell(null)) : cell ? <CellDialog result={result} at={cell} text={text} dialect={dialect} editable={editable} onRun={onRun} onClose={() => setCell(null)} /> : null}
    </>
  );
}

// The row's own key, or null when it does not tell the row: a column that is not there, a value that
// is not whole.
function keyOf(result: Result, row: number, key: readonly string[]): Value[] | null {
  const pairs: Value[] = [];
  for (const name of key) {
    const at = result.columns.findIndex((c) => c.name === name);
    const value = at < 0 ? null : result.rows[row][at];
    if (value === null || result.cut.has(`${row},${at}`)) return null;
    pairs.push({ name, type: result.columns[at].type, value });
  }
  return pairs.length > 0 ? pairs : null;
}

// A change of a cell is a statement: written, shown, and run only once confirmed (ADR-0237 §6).
function CellDialog({ result, at: [row, col], text, dialect, editable, onRun, onClose }: { result: Result; at: [number, number]; text: WorkbenchText; dialect: Dialect | null; editable: Editable | null; onRun: (statement: string) => void; onClose: () => void }) {
  const value = result.rows[row][col];
  const cut = result.cut.has(`${row},${col}`);
  const key = editable && !cut && !dialect?.notWritten?.has(result.columns[col].type) ? keyOf(result, row, editable.key) : null;
  const [draft, setDraft] = useState<{ value: string; isNull: boolean } | null>(null);
  const statement = draft && dialect && editable && key ? updateCell(dialect, editable.relation, { ...result.columns[col], value: draft.isNull ? null : draft.value }, key) : null;
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent>
        <DialogTitle>{text.cell(result.columns[col].name, row + 1)}</DialogTitle>
        <DialogDescription>{result.columns[col].type}</DialogDescription>
        {draft === null ? (
          <pre className={codeClass} tabIndex={0} aria-label={text.cellTitle}>{value === null ? <em>NULL</em> : value}</pre>
        ) : (
          <>
            <label className="grid gap-1">{text.value}<Textarea value={draft.value} disabled={draft.isNull} spellCheck={false} onChange={(e) => setDraft({ ...draft, value: e.target.value })} /></label>
            <label className="flex items-center gap-2"><Checkbox checked={draft.isNull} onChange={(e) => setDraft({ ...draft, isNull: e.target.checked })} />{text.setNull}</label>
            <p className="m-0">{text.editPreview}</p>
            <pre className={codeClass} tabIndex={0} aria-label={text.editPreview}><code>{statement}</code></pre>
          </>
        )}
        {cut ? <p className={mutedTextClass}>{text.cellCut}</p> : null}
        {result.quoted.has(`${row},${col}`) ? <p className={mutedTextClass}>{text.cellQuoted}</p> : null}
        <div className={formActionsClass}>
          {statement ? <Button type="button" variant="danger" onClick={() => { onRun(statement); onClose(); }}>{text.editConfirm}</Button> : null}
          {key && draft === null ? <Button type="button" variant="secondary" onClick={() => setDraft({ value: value ?? "", isNull: value === null })}>{text.edit}</Button> : null}
          <Button type="button" variant="ghost" onClick={onClose}>{text.close}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
