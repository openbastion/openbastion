// The portal's French text (ADR-0075 § 8: labels are the application's own). One place, so that a
// translation later replaces this module and nothing else.
export const text = {
  brand: "OpenBastion",
  tagline: "Portail",
  skip: "Aller au contenu",
  nav: { label: "Navigation du portail", sections: "Rubriques", main: "Espace personnel", home: "Accueil", homeDescription: "Votre espace et ce que le portail permet aujourd'hui" },
  sidebar: { expand: "Déplier la navigation", collapse: "Replier la navigation" },
  theme: { label: "Thème", system: "Système", light: "Clair", dark: "Sombre" },
  signOut: "Se déconnecter",
  login: {
    title: "Connexion au portail",
    username: "Identifiant",
    password: "Mot de passe",
    submit: "Se connecter",
    working: "Connexion…",
    code: "Code à usage unique",
    codeHelp: "Le code à six chiffres de votre application d'authentification.",
    verify: "Valider",
    refused: "Identifiant ou mot de passe refusé.",
    codeRefused: "Code refusé.",
    tooMany: "Trop de tentatives : réessayez dans une minute.",
    unavailable: "Le service de connexion ne répond pas. Réessayez plus tard.",
    otherFactor: "Votre compte exige un second facteur que le portail ne prend pas encore en charge (clé de sécurité, ou enrôlement). Connectez-vous à l'Admin UI.",
  },
  home: {
    title: "Mon espace",
    signedInAs: "Connecté en tant que",
    roles: "Rôles",
    noRole: "aucun",
    now: "Le portail en est à ses fondations (ADR-0075, UP-01). Vos comptes et vos sessions arriveront ici avec les lots suivants ; d'ici là, l'Admin UI les affiche.",
    decides: "Le serveur décide de chaque accès : ce que le portail montre ou masque ne donne aucun droit.",
  },
} as const;
