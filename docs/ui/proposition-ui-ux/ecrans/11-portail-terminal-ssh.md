# 11 — Portail : terminal web SSH

**Statut** [Livré] en option (`VITE_OPENBASTION_WEB_TERMINAL`, `VITE_OPENBASTION_WEB_SFTP`, désactivés par défaut) : un onglet par session, jusqu'à quatre volets, recherche, état du programme, snippets ; explorateur SFTP sur sa propre page · **Routes** `/sessions/:sessionId/terminal`, `/sessions/:sessionId/sftp` · **Décisions** [ADR-0201](../../../adr/0201-le-terminal-web-ssh-passe-par-la-gateway.md), [ADR-0202](../../../adr/0202-l-explorateur-sftp-du-navigateur-passe-par-le-proxy-et-s-audite.md), [ADR-0203](../../../adr/0203-les-snippets-sont-gardes-cote-serveur-et-ne-s-executent-jamais-seuls.md), [ADR-0204](../../../adr/0204-les-tunnels-ssh-locaux-sont-bornes-par-une-politique-de-compte.md)

![Terminal web : un onglet par session, le bouton d'ajout d'un volet et la bibliothèque de snippets](../images/11-cible-terminal-ssh.svg)

## Fonctionnalités

| Fonctionnalité | ADR |
| --- | --- |
| Terminal dans le navigateur, relayé par la Gateway [Livré] en option | 0201 |
| Un onglet par session, 1 à 4 volets [Livré] en option | 0201 |
| Explorateur SFTP, sur sa propre page [Livré] en option | 0202 |
| Snippets [Livré] | 0203 |
| Tunnels (non montrés sur la maquette) | 0204 |
| Saisie diffusée à plusieurs serveurs, hôte saisi à la main, `ProxyJump` configurable, agent forwarding | [Écarté] |

## Comportements et interactions

- « + » ouvre un onglet depuis les sessions actives de l'appelant, jamais depuis une adresse saisie.
- Chaque volet a sa connexion. Le volet qui a le clavier est désigné.
- Un collage de plusieurs lignes, ou qui contient un caractère de contrôle, est montré et confirmé avant l'envoi.
- Huit onglets au plus. Deux onglets du même compte affichent aussi l'identifiant de leur session.
- « Insérer » un snippet place le texte sans l'exécuter.
- Terminer demande confirmation et coupe tous les volets de la session.

## États et erreurs

Connexion, ouvert, coupé avec sa raison, expiré. Un volet coupé n'est jamais reconnecté ni rejoué automatiquement. Enregistrement indisponible : la connexion n'est pas ouverte, ou elle est coupée.

## Permissions

Celles de la session : son demandeur seulement, même MFA, même ticket, même enregistrement.

## Navigation et textes

Les terminaux vivent au niveau de la coque, comme les écrans distants : sur une autre page, un bandeau rappelle qu'ils restent ouverts et enregistrés, et y ramène. Se déconnecter les ferme. Mode lecteur d'écran du terminal proposé.
