// The AGPL offer of source (ADR-0167, family 19), shared by both applications' footers: the exact
// revision when the build stamped one, the repository otherwise. The configured values come from the
// build, so they are validated before they become a link — anything that is not an https GitHub
// repository, or not a full commit sha, falls back to the public repository on main.
export type LegalSource = {
  sourceURL: string;
  licenseURL: string;
  // The exact revision offered, or null when the build did not stamp one.
  revision: string | null;
};

const fallbackRepository = "https://github.com/openbastion/openbastion";
const repositoryPattern = /^https:\/\/github\.com\/[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;
const revisionPattern = /^[0-9a-f]{40}$/i;

export function legalSource(repository: string, revision: string): LegalSource {
  const configured = repositoryPattern.test(repository) ? repository : fallbackRepository;
  const exact = repositoryPattern.test(repository) && revisionPattern.test(revision);
  return {
    sourceURL: exact ? `${configured}/tree/${revision}` : configured,
    licenseURL: exact ? `${configured}/blob/${revision}/LICENSE` : `${configured}/blob/main/LICENSE`,
    revision: exact ? revision : null,
  };
}
