import { ApiError } from "../../shared/api";
import { conditionsProblem } from "../../shared/conditions";
import { text } from "../../shared/text";

// What a refused connection means for the person, in the portal's words and never the server's: the
// same for a screen, a terminal pane and the end of a session.
export type ConnectionProblem = { message: string; tone: "warning" | "danger" | "success" };

export function connectionProblem(error: unknown): ConnectionProblem {
  if (!(error instanceof ApiError)) return { message: text.sessions.errors.unexpected, tone: "danger" };
  const closed = conditionsProblem(error);
  if (closed) return { message: closed, tone: "warning" };
  switch (error.status) {
    case 401: return { message: text.catalogue.expired, tone: "warning" };
    case 403: return { message: text.sessions.errors.forbidden, tone: "danger" };
    case 404: return { message: text.sessions.errors.notFound, tone: "danger" };
    case 409: return { message: text.sessions.errors.connectConflict, tone: "warning" };
    case 429: return { message: text.sessions.errors.tooMany(error.retryAfter), tone: "warning" };
    case 503: return { message: text.sessions.errors.connectUnavailable, tone: "danger" };
    default: return { message: text.sessions.errors.unexpected, tone: "danger" };
  }
}
