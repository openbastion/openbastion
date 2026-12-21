import type { ReactNode } from "react";
import { Badge } from "@openbastion/ui";

// A remote desktop frame drawn from fixtures: never a real image, and labelled as such.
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
    <div className="relative overflow-hidden rounded-md border border-edge bg-surface-muted" data-slot="mock-screen">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-edge bg-surface px-3 py-2">
        <div className="min-w-0">
          <p className="m-0 text-[0.86rem] font-semibold text-fg">{title}</p>
          {subtitle ? <p className="m-0 text-[0.78rem] text-fg-secondary">{subtitle}</p> : null}
        </div>
        <div className="flex items-center gap-2">
          {timecode ? <span className="font-mono text-[0.78rem] tabular-nums text-fg-secondary">{timecode}</span> : null}
          <Badge tone="warning">Image simulée</Badge>
        </div>
      </div>
      <div className="relative grid min-h-[15rem] place-items-center bg-canvas p-3 sm:p-5">
        <div className="w-full max-w-[42rem] overflow-hidden rounded-sm border border-edge bg-surface shadow-sm">
          <div className="flex items-center gap-2 border-b border-edge bg-surface-muted px-3 py-1.5">
            <span className="h-2 w-2 rounded-full bg-danger" aria-hidden="true" />
            <span className="h-2 w-2 rounded-full bg-warning" aria-hidden="true" />
            <span className="h-2 w-2 rounded-full bg-success" aria-hidden="true" />
            <span className="ms-2 truncate text-[0.72rem] text-fg-secondary">Bureau distant — données d'illustration</span>
          </div>
          <pre className="m-0 overflow-x-auto whitespace-pre-wrap p-3 font-mono text-[0.78rem] leading-relaxed text-fg">{lines.join("\n")}</pre>
        </div>
        {children ? <div className="absolute inset-0">{children}</div> : null}
      </div>
    </div>
  );
}
