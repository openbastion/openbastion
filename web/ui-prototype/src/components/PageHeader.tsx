import type { ReactNode } from "react";

export function PageHeader({
  eyebrow,
  title,
  subtitle,
  hints,
  actions,
}: {
  eyebrow: string;
  title: string;
  subtitle: string;
  hints?: string[];
  actions?: ReactNode;
}) {
  return (
    <header className="page-head">
      <div className="page-head__top">
        <div className="stack-sm min0">
          <span className="page-head__eyebrow">{eyebrow}</span>
          <h1 className="page-head__title">{title}</h1>
          <p className="page-head__lede">{subtitle}</p>
        </div>
        {actions ? <div className="row">{actions}</div> : null}
      </div>
      {hints && hints.length > 0 ? (
        <ul className="page-notes">
          {hints.map((hint) => (
            <li key={hint}>{hint}</li>
          ))}
        </ul>
      ) : null}
    </header>
  );
}
