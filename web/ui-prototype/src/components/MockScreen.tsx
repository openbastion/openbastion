import type { ReactNode } from "react";
import { Badge } from "../design/ui";

// Image distante dessinée à partir des fixtures : jamais une image réelle, et étiquetée comme telle.
export function MockScreen({
  title,
  subtitle,
  timecode,
  lines,
  children,
}: {
  title: string;
  subtitle?: string;
  timecode?: string;
  lines: string[];
  children?: ReactNode;
}) {
  return (
    <div className="mock-screen" data-slot="mock-screen">
      <div className="mock-screen__bar">
        <div className="min-w-0">
          <p className="mock-screen__title">{title}</p>
          {subtitle ? <p className="mock-screen__sub">{subtitle}</p> : null}
        </div>
        <div className="mock-screen__meta">
          {timecode ? <span className="tabular">{timecode}</span> : null}
          <Badge tone="warn">Image simulée</Badge>
        </div>
      </div>
      <div className="mock-screen__stage">
        <div className="mock-screen__window">
          <div className="mock-screen__chrome">
            <span className="mock-screen__dot mock-screen__dot--r" aria-hidden="true" />
            <span className="mock-screen__dot mock-screen__dot--y" aria-hidden="true" />
            <span className="mock-screen__dot mock-screen__dot--g" aria-hidden="true" />
            <span className="ms-2">Bureau distant — données d'illustration</span>
          </div>
          <pre className="mock-screen__lines">{lines.join("\n")}</pre>
        </div>
        {children ? <div className="mock-screen__overlay">{children}</div> : null}
      </div>
    </div>
  );
}
