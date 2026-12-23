import type { ComponentType } from "react";

// ADR-0195: the places where a demonstration build shows simulated screens. This file is what
// every production build contains — nothing. In a demonstration build (OPENBASTION_DEMO_SCREENS=1)
// vite.config.ts resolves it to pages/mockup/index.ts instead, which must export the same names.
export const DemoSessions: ComponentType | null = null;
export const DemoAuditEvents: ComponentType | null = null;
