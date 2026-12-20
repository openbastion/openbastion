import type { ReactNode } from "react";
import { Alert } from "../components/Alert";

export type AppStatusPageProps = { title: string; detail: string; action?: ReactNode };

// A refusal replaces the page it refuses, so its title is the screen's own title and takes the h1
// (the outline then has one, as on every other screen). Tailwind's preflight gives a heading no
// weight of its own, so the class carries the one the `strong` had.
const statusTitleClass = "text-[1rem] font-semibold";

// Generic explicit refusals (ADR-0137 §5). The texts and the names of the missing rights belong to
// the application; the package only gives them a role and a shape.
export function AppForbiddenPage({ title, detail, action }: AppStatusPageProps) {
  return (
    <Alert tone="danger" data-status="403">
      <h1 className={statusTitleClass}>{title}</h1>
      <p>{detail}</p>
      {action}
    </Alert>
  );
}

export function AppNotFoundPage({ title, detail, action }: AppStatusPageProps) {
  return (
    <Alert tone="warning" role="status" data-status="404">
      <h1 className={statusTitleClass}>{title}</h1>
      <p>{detail}</p>
      {action}
    </Alert>
  );
}
