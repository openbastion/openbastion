export const initials = (value: string) => value.split(/[ ._-]+/).filter(Boolean).slice(0, 2).map((part) => part[0]?.toUpperCase()).join("");
export const relativeLabel = (value: string) => value;
export const protocolLabel = (value: string) => ({ ssh: "SSH", rdp: "RDP", vnc: "VNC", postgresql: "PostgreSQL", mysql: "MySQL", kubernetes: "Kubernetes", https: "HTTPS" }[value] ?? value.toUpperCase());
export const healthLabel = (value: string) => ({ healthy: "Opérationnel", degraded: "Dégradé", offline: "Hors ligne" }[value] ?? value);
