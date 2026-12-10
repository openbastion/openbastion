import { Button, surfaceClass } from "@openbastion/ui";
import { Who } from "../../shared/api";
import { text } from "../../shared/text";
import type { Catalogue } from "../resources/catalogue";
import { CatalogueProblem } from "../resources/CatalogueProblem";

// The portal's home (UP-02): who is signed in, as the token says for display, and a summary of
// what the existing APIs expose — the catalogue's size, as GET /me/accounts gave it. No other
// figure, nothing simulated (ADR-0075 § 9).
export function Home({ who, catalogue, onResources, onSignOut }: { who: Who | null; catalogue: Catalogue; onResources: () => void; onSignOut: () => void }) {
  return (
    <section className={`${surfaceClass} portal-home`} aria-labelledby="portal-home-title">
      <h1 id="portal-home-title">{text.home.title}</h1>
      <dl className="portal-identity">
        <dt>{text.home.signedInAs}</dt>
        <dd>{who?.username || "—"}</dd>
        <dt>{text.home.roles}</dt>
        <dd>{who && who.roles.length > 0 ? who.roles.join(", ") : text.home.noRole}</dd>
      </dl>
      <h2>{text.home.accountsTitle}</h2>
      {catalogue.status === "loading" ? <p role="status">{text.resources.loading}</p> : null}
      {catalogue.status === "ready" ? (
        <>
          <p>{text.home.accounts(catalogue.accounts.length, catalogue.accounts.filter((a) => a.approvalRequired).length, catalogue.truncated)}</p>
          <div><Button type="button" variant="secondary" onClick={onResources}>{text.home.seeResources}</Button></div>
        </>
      ) : null}
      {catalogue.status !== "loading" && catalogue.status !== "ready" ? <CatalogueProblem status={catalogue.status} onSignOut={onSignOut} /> : null}
      <p className="ob-muted">{text.home.decides}</p>
    </section>
  );
}
