import type { Account } from "./api";

// The protocols an account may have, as the Vault names them, with what a person reads.
export const protocols = [
  { value: "ssh", label: "SSH" },
  { value: "rdp", label: "RDP" },
  { value: "vnc", label: "VNC" },
  { value: "postgresql", label: "PostgreSQL" },
  { value: "mysql", label: "MySQL / MariaDB" },
  { value: "redis", label: "Redis / Valkey" },
  { value: "mongodb", label: "MongoDB" },
  { value: "sqlserver", label: "SQL Server" },
  { value: "kubernetes", label: "Kubernetes" },
] as const;

/** Whether an account of this protocol opens a database, in the workbench (ADR-0237). */
export const isDatabase = (protocol: string): boolean => protocol === "postgresql" || protocol === "mysql" || protocol === "redis" || protocol === "mongodb" || protocol === "sqlserver";

/** Whether the target is known by a pinned certificate. */
export const isTlsPinned = (protocol: string): boolean => protocol === "rdp" || protocol === "vnc" || isDatabase(protocol);

/** Whether an account knows the target it sends its secret to: without that, it opens no session. */
export function targetPinned(account: Account): boolean {
  if (account.protocol === "ssh") return Boolean(account.hostKeyFingerprint);
  // The authority and the name of a cluster are given with the account, never after it (ADR-0238).
  if (account.protocol === "kubernetes") return Boolean(account.kubernetes);
  return Boolean(account.tlsCertificateSha256 && account.targetDomain);
}
