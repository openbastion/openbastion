import type { ComponentType } from "react";
import i18n from "i18next";
import "../../shared/i18n"; // initialises the instance the texts below are added to
import { SimulatedAuditEvents } from "./SimulatedAuditEvents";
import { SimulatedSessions } from "./SimulatedSessions";
import en from "./locales/en";
import fr from "./locales/fr";

// The demonstration build's version of shared/demo-screens.ts (ADR-0195).
i18n.addResourceBundle("fr", "translation", fr, true);
i18n.addResourceBundle("en", "translation", en, true);

export const DemoSessions: ComponentType | null = SimulatedSessions;
export const DemoAuditEvents: ComponentType | null = SimulatedAuditEvents;
