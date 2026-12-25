# 04 — Portail : écran RDP et VNC, HUD et multi-sessions

**Statut** [Livré] · incrément 5 validé par le test E2E multi-écrans sur Gateway réelle (PR #490) · **Décisions** [ADR-0197](../../../adr/0197-l-ecran-distant-a-un-hud-et-jusqu-a-quatre-sessions-ouvertes.md), [ADR-0208](../../../adr/0208-la-latence-de-l-ecran-se-mesure-par-un-message-du-protocole.md), [ADR-0209](../../../adr/0209-chaque-redirection-rdp-est-fermee-par-defaut-et-s-ouvre-par-son-propre-adr.md), [ADR-0210](../../../adr/0210-le-multi-ecran-rdp-porte-une-disposition-de-moniteurs-bornee.md)

![Écran RDP avec onglets de sessions, barre flottante et panneau des redirections](../images/04-portail-ecran-hud.svg)

## Fonctionnalités

| Fonctionnalité | Statut |
| --- | --- |
| Écran RDP et VNC, Ctrl+Alt+Suppr, souris relative, `Ctrl+Alt+Maj+Échap` | [Livré] |
| Presse-papiers texte et redimensionnement (RDP) | [Livré], selon le compte |
| Barre flottante repliable et épinglable, plein écran, ajusté ou 1:1 | [Livré] |
| Résolution, images et octets reçus par le navigateur | [Livré] (incrément 4 : mesures du flux WebSocket navigateur) |
| Plusieurs sessions en onglets, 4 au plus | [Livré] (incrément 5 : test E2E sur Gateway réelle validé en CI) |
| Latence (RTT) | [Cible], ADR-0208 |
| Audio, disques, imprimantes, SmartCard, USB, transfert de fichiers | [Cible], ADR-0209 |
| Plusieurs moniteurs | [Cible], ADR-0210 |
| Valeur estimée, aléatoire ou fixe (« 60 FPS ») | [Écarté] |

## Comportements de la barre flottante

| Zone | Contenu |
| --- | --- |
| Identité | Compte, protocole, temps restant |
| Sécurité | Mention **Enregistrée**, visible même barre repliée |
| Affichage | Plein écran, ajusté ou 1:1 |
| Saisie | Ctrl+Alt+Suppr, presse-papiers, pointeur relatif, rendre le clavier |
| Session | Reconnecter, **Fermer l'écran**, **Terminer la session** |

- « Fermer l'écran » laisse la session active. « Terminer » la coupe, après confirmation.
- Non épinglée, la barre se replie après 3 s et revient au survol du bord haut ou au focus clavier.
- Elle ne se replie pas si un panneau est ouvert, si elle a le focus ou si l'expiration est proche.

## Multi-sessions

- Un onglet par écran, avec sa propre connexion. Un seul reçoit le clavier.
- Les onglets masqués restent connectés et enregistrés, et le disent.
- Un onglet masqué n'envoie aucun redimensionnement.
- Les écrans vivent au niveau de la coque : changer de page ne les coupe pas.
- La déconnexion du portail les ferme tous.

## Clavier

Quand l'écran distant a le focus, aucun raccourci de la page ne s'exécute. Le portail n'a pas de raccourci global aujourd'hui ; le défaut observé est dans l'Admin UI, et les raccourcis ajoutés au portail suivent la même règle : [ADR-0197](../../../adr/0197-l-ecran-distant-a-un-hud-et-jusqu-a-quatre-sessions-ouvertes.md).

## États et erreurs

Cycle : connexion, attente de la première image enregistrée, écran affiché, fermé avec sa raison, « Rouvrir l'écran » si la session est encore active. Les raisons existantes restent traduites : session terminée, révoquée ou expirée, enregistrement indisponible ou perdu, saisie refusée, cible injoignable ou non reconnue, certificat inattendu, TLS ou NLA exigé, version ou encodage non pris en charge, identifiants refusés, Kerberos, rattachement périmé, flux invalide, connexion perdue.

## Permissions

Écran réservé au demandeur d'une session active. Presse-papiers par sens, selon le compte. Un choix de canal refusé (`403`) est expliqué.

## Données et contrats

`POST /sessions/{sessionId}/connect` (cookie `ob_session_attach`, chemin propre à la session, `HttpOnly`, `SameSite=Strict`), `POST /sessions/{sessionId}/attach-ticket` (ticket à usage unique, 30 secondes), puis `/sessions/{id}/screen` avec ce cookie et le ticket dans le premier message ([ADR-0201](../../../adr/0201-le-terminal-web-ssh-passe-par-la-gateway.md)). Le message d'accueil donne les droits de presse-papiers, le redimensionnement (640 × 480 à 2560 × 1600) et l'échéance.

## Navigation et textes

Espace de clés `hud` et `transfers`. `ScreenView` reçoit ses textes de l'application.

## Limite de la maquette

Le bureau distant, les mesures et les noms sont des données d'illustration.
