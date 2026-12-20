import { AppLegalNotice, legalSource } from "@openbastion/ui";
import { text } from "./text";

// The AGPL offer of source of this build: its exact revision when one was stamped, the repository
// otherwise (legalSource validates both before they become a link).
const source = legalSource(__OPENBASTION_SOURCE_REPOSITORY__, __OPENBASTION_SOURCE_REVISION__);

// The AGPL source and licence notice of the connected shell (ADR-0167, family 19): the Admin UI
// renders the same footer (AppLegalNotice). The sign-in page carries the notice in the brand panel;
// a signed-in user reads it here, as §13 requires of a network service.
export function LegalNotice() {
  return (
    <AppLegalNotice
      notice={text.legal.notice}
      label={text.legal.aria}
      linksLabel={text.legal.linksAria}
      links={[
        {
          href: source.sourceURL,
          label: source.revision ? text.legal.source(source.revision.slice(0, 12)) : text.legal.sourceUnknown,
        },
        { href: source.licenseURL, label: text.legal.license },
      ]}
    />
  );
}
