import { ReactNode } from "react";
import { PanelText, PortalKind } from "./text";

export type AuthShellProps = {
  portal: PortalKind;
  // The brand panel's words; without them, the page is the column alone.
  panel?: PanelText;
  // The application's language choice, at the top of the column (the portal has none).
  language?: ReactNode;
  // Under the card: a line of help, then the application's legal links.
  help?: string;
  legal?: ReactNode;
  children: ReactNode;
};

// The attribute that selects an application's accent in foundation.css (ADR-0168): the colour is
// a token's, never a prop, so that check-contrast.mjs measures every pair the page can draw.
export const portalAttribute = (portal: PortalKind) => (portal === "admin-ui" ? "admin" : "user");

// AuthShell: the sign-in page of both applications (ADR-0168), after the reference screen
// openbastion-auth-connexion.svg — the brand panel on the left, the column on the right with the
// language, the card the application puts in it, then help and legal links. Below 700 px the panel
// goes, as it did in the Admin UI. Utilities on the tokens only (ADR-0166). The page stays light
// in both themes (foundation.css): its tokens do not follow the dark theme, nor do native controls.
export function AuthShell({ portal, panel, language, help, legal, children }: AuthShellProps) {
  return (
    <main
      id="main-content"
      data-portal={portalAttribute(portal)}
      className="m-0 min-h-screen w-full max-w-none overflow-hidden bg-login-canvas p-0 text-login-text [color-scheme:light] max-[700px]:overflow-auto"
    >
      {language ? <div className="fixed right-[6.75rem] top-[2.4rem] z-[5] text-login-muted max-[900px]:right-8 max-[700px]:right-4 max-[700px]:top-4">{language}</div> : null}
      <div
        className={
          panel
            ? "grid min-h-screen w-full grid-cols-[var(--ob-login-panel-width)_minmax(0,_1fr)] overflow-hidden max-[900px]:grid-cols-[minmax(0,_0.85fr)_minmax(0,_1.15fr)] max-[900px]:overflow-y-auto max-[700px]:grid-cols-[minmax(0,_1fr)]"
            : "grid min-h-screen w-full grid-cols-[minmax(0,_1fr)]"
        }
      >
        {panel ? <BrandPanel text={panel} /> : null}
        <div className="flex min-h-screen min-w-0 flex-col items-center bg-login-canvas px-12 pb-8 pt-[var(--ob-login-content-padding-top)] max-[900px]:px-8 max-[900px]:pb-6 max-[900px]:pt-[8rem] max-[700px]:px-5 max-[700px]:pt-[6rem]">
          <div className="w-full max-w-[var(--ob-login-content-width)]">{children}</div>
          {help || legal ? (
            <footer className="mt-auto w-full max-w-[var(--ob-login-content-width)] border-t border-login-border pt-12 text-center text-xs text-login-muted">
              {help ? <p className="m-0 mb-7">{help}</p> : null}
              {legal ? <div className="flex flex-wrap items-center justify-center gap-x-3 gap-y-1">{legal}</div> : null}
            </footer>
          ) : null}
        </div>
      </div>
    </main>
  );
}

function BrandPanel({ text }: { text: PanelText }) {
  return (
    <aside
      aria-label={text.aria}
      className="flex min-h-screen min-w-0 flex-col bg-login-panel px-[var(--ob-login-panel-padding-x)] pb-[2.625rem] pt-[var(--ob-login-panel-padding-top)] text-login-panel-text max-[900px]:overflow-y-auto max-[900px]:px-8 max-[900px]:pb-[1.8rem] max-[900px]:pt-10 max-[700px]:hidden"
    >
      <div className="flex min-h-[2.625rem] items-center gap-[0.875rem]">
        <span aria-hidden="true" className="grid h-[2.625rem] w-10 flex-none place-items-center">
          <svg viewBox="0 0 26 34" fill="none" className="block h-[2.125rem] w-[1.625rem]">
            <path d="M13 0L0 5.5V15.5C0 23.8 5.5 31.2 13 33C20.5 31.2 26 23.8 26 15.5V5.5L13 0Z" fill="var(--ob-color-login-panel-text)" />
            <path d="M13 4L6 7V13C6 17.5 9 21.5 13 22.5C17 21.5 20 17.5 20 13V7L13 4Z" fill="var(--ob-color-login-panel-mark-accent)" />
            <circle cx="13" cy="12.5" r="2" fill="var(--ob-color-login-panel)" />
            <path d="M13 14.5V17.5" stroke="var(--ob-color-login-panel)" strokeWidth="1.8" strokeLinecap="round" />
          </svg>
        </span>
        <div className="grid gap-[0.18rem]">
          <strong className="text-[1.375rem] font-bold leading-[1.05] tracking-[-0.01em] text-login-panel-text">{text.brand}</strong>
          <span className="text-[0.594rem] tracking-[0.06em] text-login-panel-muted">{text.product}</span>
        </div>
      </div>
      <div className="mt-[9.65rem] w-full max-[900px]:mt-[clamp(4rem,12vh,9.65rem)]">
        <p className="m-0 mb-8 text-[0.65625rem] font-bold tracking-[0.06em] text-login-panel-accent">{text.eyebrow}</p>
        <h2 aria-label={text.title.join(" ")} className="m-0 mb-[1.125rem] w-full text-[2.375rem] font-bold leading-[1.47] tracking-[-0.02em] text-login-panel-text">
          {text.title.map((line) => (
            <span key={line} className="block">{line}</span>
          ))}
        </h2>
        <p className="m-0 max-w-[28rem] text-[0.9375rem] leading-[1.47] text-login-panel-muted">{text.description}</p>
      </div>
      <section aria-label={text.securityTitle} className="mt-[5.3rem] min-h-[12.5rem] w-full max-w-[28rem] rounded-[var(--ob-login-security-card-radius)] bg-login-panel-raised p-6 text-login-panel-text max-[900px]:mt-[clamp(2rem,5vh,5rem)]">
        <h3 className="m-0 mb-8 flex items-center gap-[0.9rem] text-[0.9375rem] font-semibold text-login-panel-text">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" className="h-7 w-[1.375rem] flex-none">
            <path d="M12 22s8-4 8-11V5l-8-3-8 3v6c0 7 8 11 8 11Z" />
          </svg>
          {text.securityTitle}
        </h3>
        <ul className="m-0 grid list-none gap-4 p-0 text-[0.84375rem] leading-[1.4] text-login-panel-body">
          {text.guarantees.map((g) => (
            <li key={g}>{g}</li>
          ))}
        </ul>
      </section>
      <footer className="mt-auto grid gap-[1.1rem] pt-8 text-[0.71875rem] leading-[1.2] text-login-panel-footer">
        {text.footer.map((line, i) => (
          <span key={line} className={i === 0 ? "text-[0.6875rem] font-semibold tracking-[0.04em] text-login-panel-body" : undefined}>{line}</span>
        ))}
      </footer>
    </aside>
  );
}
