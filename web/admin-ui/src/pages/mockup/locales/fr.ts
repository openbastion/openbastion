// Texts of the simulated screens. They live here, not in shared/i18n/locales, so that a production
// build carries none of them (ADR-0195).
export default {
  simulated: {
    badge: "Données simulées",
    badgeTitle: "Ces valeurs sont fictives : l’API publique ne les fournit pas (ADR-0195).",
    sessions: {
      title: "Sessions actives",
      note: "Inspectez le flux, prenez la main (partagé ou exclusif) ou ouvrez une session administrative.",
      admin: "Ouvrir une session admin",
      adminDescription: "Ouvre une session administrative simulée sur la cible choisie. Rien n’est envoyé au serveur.",
      launch: "Lancer",
      adminOrigin: "Admin",
      columns: { session: "Session", user: "Utilisateur", target: "Cible et protocole", duration: "Durée", rtt: "RTT / FPS", state: "État", actions: "Actions" },
      states: { active: "En cours", takeover: "Prise en main" },
    },
    takeOver: {
      action: "Prendre la main",
      actions: { shared: "Prise en main partagée", exclusive: "Prise en main exclusive" },
      openAria: "Prise en main ({{mode}}) de la session {{id}}",
      title: "Prendre la main sur {{id}} ?",
      confirm: "Prendre la main",
      modes: {
        shared: "Partagé",
        exclusive: "Exclusif",
        sharedDetail: "L’opérateur et vous contrôlez la session ensemble (simulation).",
        exclusiveDetail: "L’opérateur perd le contrôle de la session tant que vous la gardez (simulation).",
      },
    },
    inspect: {
      action: "Inspecter",
      openAria: "Inspecter la session {{id}}",
      title: "Inspection de {{id}}",
      description: "Flux et activité simulés d’une session en cours.",
      streamAria: "Aperçu simulé du flux de la session",
      activity: "Activité récente",
      noActivity: "Aucune activité simulée.",
    },
    audit: {
      title: "Événements structurés",
      note: "Événements horodatés en UTC (ISO 8601).",
      actor: "Acteur",
      target: "Cible",
      outcome: "Résultat",
      outcomes: { success: "succès", denied: "refusé" },
    },
  },
};
