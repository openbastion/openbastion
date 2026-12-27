export type DemoPersona = "global-admin" | "security-operator" | "tenant-admin";
export const demoPersonas: { id: DemoPersona; label: string; initials: string; description: string }[] = [
  { id: "global-admin", label: "Global Admin", initials: "GA", description: "Administration plateforme" },
  { id: "security-operator", label: "Security Operator", initials: "SO", description: "Supervision et investigation" },
  { id: "tenant-admin", label: "Tenant Admin", initials: "TA", description: "Administration du tenant" },
];
