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
] as const;

/** Whether an account of this protocol opens a database, in the workbench (ADR-0237). */
export const isDatabase = (protocol: string): boolean => protocol === "postgresql" || protocol === "mysql" || protocol === "redis" || protocol === "mongodb" || protocol === "sqlserver";

/** Whether the target is known by a pinned certificate. */
export const isTlsPinned = (protocol: string): boolean => protocol === "rdp" || protocol === "vnc" || isDatabase(protocol);
