export type DemoProtocol = "ssh" | "rdp" | "vnc" | "postgresql" | "mysql" | "kubernetes" | "https";
export type DemoHealth = "healthy" | "degraded" | "offline";
export type DemoEnvironment = "Production" | "Staging" | "Development";
export interface DemoResource {
  id: string; name: string; description: string; protocol: DemoProtocol; environment: DemoEnvironment;
  host: string; group: string; health: DemoHealth; lastAccess: string; favorite: boolean; tags: string[];
}
export interface DemoSession {
  id: string; resourceId: string; resourceName: string; protocol: DemoProtocol; user: string;
  status: "active" | "recorded" | "ended"; startedAt: string; duration: string; risk: "low" | "medium" | "high";
}
export interface DemoRequest {
  id: string; resourceName: string; protocol: DemoProtocol; requestedAt: string;
  status: "pending" | "approved" | "rejected"; duration: string; justification: string;
}
