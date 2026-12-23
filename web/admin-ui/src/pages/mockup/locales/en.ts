// Texts of the simulated screens. They live here, not in shared/i18n/locales, so that a production
// build carries none of them (ADR-0195).
export default {
  simulated: {
    badge: "Simulated data",
    badgeTitle: "These values are fictitious: the public API does not provide them (ADR-0195).",
    sessions: {
      title: "Active sessions",
      note: "Inspect the stream, take over (shared or exclusive) or open an administrative session.",
      admin: "Open an admin session",
      adminDescription: "Opens a simulated administrative session on the chosen target. Nothing is sent to the server.",
      launch: "Launch",
      adminOrigin: "Admin",
      columns: { session: "Session", user: "User", target: "Target and protocol", duration: "Duration", rtt: "RTT / FPS", state: "State", actions: "Actions" },
      states: { active: "Running", takeover: "Taken over" },
    },
    takeOver: {
      action: "Take over",
      actions: { shared: "Shared take-over", exclusive: "Exclusive take-over" },
      openAria: "Take over ({{mode}}) session {{id}}",
      title: "Take over {{id}}?",
      confirm: "Take over",
      modes: {
        shared: "Shared",
        exclusive: "Exclusive",
        sharedDetail: "The operator and you control the session together (simulation).",
        exclusiveDetail: "The operator loses control of the session while you hold it (simulation).",
      },
    },
    inspect: {
      action: "Inspect",
      openAria: "Inspect session {{id}}",
      title: "Inspection of {{id}}",
      description: "Simulated stream and activity of a running session.",
      streamAria: "Simulated preview of the session stream",
      activity: "Recent activity",
      noActivity: "No simulated activity.",
    },
    audit: {
      title: "Structured events",
      note: "Events timestamped in UTC (ISO 8601).",
      actor: "Actor",
      target: "Target",
      outcome: "Result",
      outcomes: { success: "success", denied: "denied" },
    },
  },
};
