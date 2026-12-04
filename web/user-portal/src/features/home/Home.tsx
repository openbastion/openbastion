import { Who } from "../../shared/api";
import { text } from "../../shared/text";

// The portal's home (UP-01): who is signed in, as the token says for display, and what the portal
// does today. No figure, no count, no simulated data (ADR-0075 § 9).
export function Home({ who }: { who: Who | null }) {
  return (
    <section className="ob-surface portal-home" aria-labelledby="portal-home-title">
      <h1 id="portal-home-title">{text.home.title}</h1>
      <dl className="portal-identity">
        <dt>{text.home.signedInAs}</dt>
        <dd>{who?.username || "—"}</dd>
        <dt>{text.home.roles}</dt>
        <dd>{who && who.roles.length > 0 ? who.roles.join(", ") : text.home.noRole}</dd>
      </dl>
      <p>{text.home.now}</p>
      <p className="ob-muted">{text.home.decides}</p>
    </section>
  );
}
