import { Alert, Button } from "@openbastion/ui";
import { text } from "../../shared/text";
import type { Catalogue } from "./catalogue";

// Why the catalogue is not shown, in the portal's words — never the server's (ADR-0075 § 6).
export function CatalogueProblem({ status, onSignOut }: { status: Exclude<Catalogue["status"], "loading" | "ready">; onSignOut: () => void }) {
  if (status === "expired") {
    return (
      <Alert tone="warning">
        {text.catalogue.expired}{" "}
        <Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button>
      </Alert>
    );
  }
  return <Alert tone="danger">{status === "tooMany" ? text.catalogue.tooMany : text.catalogue.unavailable}</Alert>;
}
