import { useId, useState } from "react";
import { Alert, Badge, Button, Input, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow, surfaceClass } from "@openbastion/ui";
import { text } from "../../shared/text";
import { matches, type Catalogue } from "./catalogue";
import { CatalogueProblem } from "./CatalogueProblem";

// The portal's resources (ADR-0075, UP-02): the caller's catalogue, and a search over what it
// exposes. Every value is rendered as text. Nothing here grants anything: the server decides each
// session, and a catalogue account can still be refused (ADR-0161).
export function Resources({ catalogue, onReload, onSignOut }: { catalogue: Catalogue; onReload: () => void; onSignOut: () => void }) {
  const [query, setQuery] = useState("");
  const searchId = useId();
  const loading = catalogue.status === "loading";
  return (
    <section className={`${surfaceClass} portal-resources`} aria-labelledby="portal-resources-title" aria-busy={loading}>
      <div className="portal-section-head">
        <h1 id="portal-resources-title">{text.resources.title}</h1>
        <Button type="button" variant="secondary" onClick={onReload} disabled={loading}>{text.resources.reload}</Button>
      </div>
      <p className="ob-muted">{text.resources.intro}</p>
      {loading ? <p role="status">{text.resources.loading}</p> : null}
      {catalogue.status === "ready" ? (
        <>
          {catalogue.truncated ? <Alert tone="warning">{text.resources.truncated}</Alert> : null}
          {catalogue.accounts.length === 0 ? (
            <p role="status">{text.resources.empty}</p>
          ) : (
            <CatalogueTable accounts={catalogue.accounts} query={query} setQuery={setQuery} searchId={searchId} />
          )}
        </>
      ) : null}
      {catalogue.status !== "loading" && catalogue.status !== "ready" ? <CatalogueProblem status={catalogue.status} onSignOut={onSignOut} /> : null}
    </section>
  );
}

function CatalogueTable({ accounts, query, setQuery, searchId }: {
  accounts: Extract<Catalogue, { status: "ready" }>["accounts"];
  query: string;
  setQuery: (q: string) => void;
  searchId: string;
}) {
  const shown = accounts.filter((a) => matches(a, query));
  return (
    <>
      <div className="portal-search" role="search">
        <label htmlFor={searchId}>{text.resources.search}</label>
        <Input id={searchId} type="search" value={query} maxLength={200} autoComplete="off" spellCheck={false} onChange={(e) => setQuery(e.target.value)} />
      </div>
      <p role="status" className="ob-muted">{text.resources.shown(shown.length, accounts.length)}</p>
      {shown.length === 0 ? (
        <p>{text.resources.noMatch}</p>
      ) : (
        <Table>
          <TableCaption>{text.resources.caption}</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead>{text.resources.name}</TableHead>
              <TableHead>{text.resources.id}</TableHead>
              <TableHead>{text.resources.protocol}</TableHead>
              <TableHead>{text.resources.approval}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {shown.map((a) => (
              <TableRow key={a.id}>
                <TableCell>{a.name || "—"}</TableCell>
                <TableCell><code>{a.id}</code></TableCell>
                <TableCell>{a.protocol}</TableCell>
                <TableCell>
                  {a.approvalRequired
                    ? <Badge tone="warning">{text.resources.approvalRequired}</Badge>
                    : <Badge tone="neutral">{text.resources.approvalNone}</Badge>}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </>
  );
}
