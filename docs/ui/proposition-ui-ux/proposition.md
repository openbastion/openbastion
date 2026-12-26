# Proposition de concept UI/UX — **OpenBastion** (`user-portal` et `admin-ui`)

**Version 2, 11 décembre 2026.** Base : dépôt `openbastion/openbastion` au commit `9b65257` et archive `openbastion.zip` (non versionnée). Au commit `b68f1d8`, les valeurs de tokens et le hook des raccourcis cités ici sont inchangés.

**Validée par Bony Kiss le 11 décembre 2026**, après examen des 13 maquettes. La validation porte sur la conception : les statuts du §0 restent inchangés et rien n'est livré de ce fait.

Ce document est une proposition, pas un ADR. Tout ce qui demande un nouveau contrat serveur passe d'abord par un ADR.

Les maquettes, les spécifications écran par écran et la liste des ADR sont dans le [README de ce dossier](README.md). Les écarts trouvés après la validation sont au [§11](#11-écarts-constatés-après-la-validation).

* **`user-portal`** : accès rapide, autonomie et confort d'usage au quotidien.
* **`admin-ui`** : contrôle, observabilité, gouvernance et intervention encadrée.

## 0. Comment lire ce document

| Statut | Signification | Affichage |
| --- | --- | --- |
| **[Livré]** | Présent dans le dépôt et branché sur l'API | À conserver |
| **[Interface]** | Réalisable côté navigateur avec les contrats actuels | À construire |
| **[Cible]** | Demande un ADR, un contrat et du développement serveur | **Rien** avant livraison : ni bouton grisé, ni donnée d'exemple |
| **[Écarté]** | Contraire à une règle de sécurité ou d'architecture | Jamais |

Le « bouton grisé avec le droit nécessaire » (ADR-0131) vaut pour une action **qui existe** et que l'utilisateur n'a pas le droit de faire. Il ne sert pas à annoncer une fonction absente.

Une interaction visible dans un prototype ne prouve aucune capacité. Les statuts viennent de la lecture du code, pas d'essais sur une instance. Un seul point a été vérifié par un test automatisé (8.1).

---

## 1. Synthèse des fonctionnalités demandées

| Domaine | [Livré] | [Interface] | [Cible] | [Écarté] |
| --- | --- | --- | --- | --- |
| **User Portal** | Catalogue, recherche par nom, identifiant et protocole, sessions | Hub enrichi, favoris locaux, reprise rapide | État, latence et tags des cibles | Téléchargement `.rdp`, adresse de la cible |
| **RDP** | Écran RDP/VNC, Ctrl+Alt+Suppr, presse-papiers texte (RDP), redimensionnement, reconnexion | HUD flottant, plein écran, multi-sessions (à tester), débit et images reçus | RTT, multi-écrans, audio, disques, imprimantes, USB, SmartCard, transfert de fichiers | Connexion directe, Tailscale ou WireGuard côté navigateur |
| **SSH** | Ticket à usage unique pour client natif ; SFTP, scp et rsync par le proxy | Hub SSH (vue filtrée) | Terminal web, onglets, split view, explorateur SFTP, snippets, tunnels | Hôte saisi à la main, `ProxyJump` configurable, agent forwarding |
| **Admin UI** | Demande de session, écran du demandeur, terminaison, historique, rejeu, Inspection Drawer, liste des sessions actives lisibles | Lancement depuis une ressource | Shadow, Take-Over, session au nom d'un tiers, identité éphémère | Toute prise de contrôle simulée en production |
| **Authentification** | Connexion locale, LDAP, OIDC, passkey ; enrôlement TOTP et WebAuthn ; clés (liste, renommage) | Assistant WebAuthn en 4 étapes | Auto-révocation, test d'une clé, portée par clé | Choix de l'attestation ou de `userVerification` par l'utilisateur, simulateur |
| **Design system** | `@openbastion/ui`, `design-tokens`, `icons`, `auth-ui`, `screen` | Nouveaux composants communs | — | Palettes et paquets d'icônes des prototypes |

---

## 2. Décisions validées le 11 décembre 2026

| # | Question | Constat | Décision retenue |
| --- | --- | --- | --- |
| **D1** | Quelle palette fait foi ? | La planche de `reference-screens` donne Navy `#0B1F3B`, Cyan `#00D1FF`, Blue `#0B5ED7`. Les tokens actuels ont un accent `#2563EB` et un fond de navigation `#0D2137`. L'écart est déjà noté dans `ecarts-admin-ui.md`. | Aligner les tokens sur la planche, dans `design-tokens` uniquement. |
| **D2** | Quelle typographie ? | Figma : Inter et IBM Plex Mono. Tokens : `system-ui` et `ui-monospace`. | Adopter Inter et IBM Plex Mono, polices hébergées par la Gateway. |
| **D3** | Que faire des écrans simulés déjà dans l'Admin UI ? | `pages/mockup/` affiche RTT, FPS, prise en main, session admin, inspection et événements d'audit fictifs, avec un badge. L'ADR-0164 qui le permettait n'a jamais été accepté ; ADR-0195 le remplace depuis le 23 décembre 2026. | Retirer ces écrans de la version de production. Les garder au besoin en build de démonstration. |
| **D4** | Plusieurs écrans simultanés dans le portail ? | Le portail n'en affiche qu'un aujourd'hui. | Oui, après un test de bout en bout, avec un plafond. |
| **D5** | Les favoris restent-ils dans le navigateur ? | Seuls des réglages non sensibles y sont stockés (ADR-0075). Une liste de comptes favoris renseigne un peu sur les accès. | Stockage local par identité, identifiants seuls. Passer côté serveur si c'est jugé trop exposé. |

La v1 proposait le thème sombre par défaut. La v2 **conserve les défauts actuels** (clair dans l'Admin UI, système dans le portail) ; le sombre reste au choix.

---

## 3. Analyse des prototypes

| Prototype | Constat | Verdict |
| --- | --- | --- |
| `admin-ui/v6` | Mêmes sources que `v1`, sauf `AdminContext.jsx` | **Référence visuelle** admin |
| `admin-ui/v2`, `v4` | Identiques entre elles ; `App.jsx` importe `./components/AppShell`, absent | Écarter (ne se construisent pas en l'état) |
| `admin-ui/v3`, `v5` | Identiques entre elles ; sans `AdminLaunchModal` ni `TakeOverModal` | Écarter |
| `user-portal/v2` | Bannière Take-Over plus complète que `v1` (mode, administrateur, motif) | **Référence visuelle** portail |
| `auth-standalone` | Parcours en deux volets ; étapes simulées par temporisation ; codes de récupération écrits en dur | Reprendre la composition seule |
| `auth-ui-package` | Dépassé par `web/packages/auth-ui` | Écarter |
| `openbastion-icons` | Les 124 icônes ont un homonyme dans `web/packages/icons` ; sa palette concorde avec la planche (D1) | Ne pas importer |
| `nexus-ssh-prototype` | Identique à la copie du dépôt ; commandes simulées | Idées d'ergonomie seulement |
| `web/nexus-rdp-prototype` (dépôt) | Connexions, mesures, transferts et réveil réseau simulés | Idées d'ergonomie du HUD seulement |
| `ui-ux-portal.md` | Brouillon antérieur | Une idée reprise : aperçu de l'impact d'une politique |

### Simulations à ne jamais porter telles quelles

* **SSH** : réponses de commandes inventées, connexion directe rapide, tunnels activés par un simple état local.
* **RDP** : connexion ad hoc, latence tirée au hasard, capture d'écran et envoi de fichiers fictifs.
* **Take-Over** : seul un état React change. La bannière du portail a un bouton « Masquer », contraire à l'exigence d'une bannière persistante.
* **Authentification** : validation, enrôlement et audit locaux.

---

## 4. Principes communs et design system

### 4.1 Couleurs, typographie, icônes

Les composants consomment des **rôles sémantiques**, jamais de valeurs hexadécimales (`make ui-tokens-test` le contrôle pour les applications).

| Usage | Rôle | Toujours accompagné de |
| --- | --- | --- |
| Session active, connexion établie | `--ob-color-success` | icône et libellé |
| En attente, expiration proche | `--ob-color-warning` | icône et libellé |
| Refus, échec, coupure, Break-Glass | `--ob-color-danger` | icône et libellé |
| Action principale, sélection, filtre actif | `--ob-color-accent` | forme ou état ARIA |

Les couleurs de la v1 (`#0B0F17`, `#10B981`, `#F59E0B`, etc.) sont abandonnées au profit de ces rôles.

D1 étant acceptée, trois limites de contraste s'imposent (calculées, seuil 4,5:1 pour le texte courant) :

* Cyan `#00D1FF` sur blanc : **1,82:1**. Le cyan sert sur fond Navy (9,08:1), pas en texte sur fond clair.
* Blue `#0B5ED7` sur Dark `#101F32` : **2,85:1**. Le thème sombre a besoin d'un accent éclairci.
* Slate `#64748B` sur `#F4F7FB` : **4,43:1**, juste sous le seuil.

Valeurs validées sur les maquettes 09 et 13. Elles sont **dérivées** des écrans de référence et ne figurent pas toutes sur la planche officielle :

| Rôle | Clair | Sombre |
| --- | --- | --- |
| Fond | `#F4F7FB` | `#0B1726` |
| Surface | `#FFFFFF` | `#101F32` |
| Surface secondaire | — | `#162A42` |
| Bordure | `#E2E8F0` | `#26405E` |
| Texte | `#0B1F3B` | `#EAF2FC` |
| Texte secondaire sur le fond | `#52627A` | `#9EB0C7` |
| Accent / texte sur l'accent | `#0B5ED7` / `#FFFFFF` | `#00D1FF` / `#0B1F3B` |

La police à chasse fixe est réservée aux identifiants, hôtes, ports, tickets et commandes. Les icônes viennent de `@openbastion/icons`.

### 4.2 Composants communs

| Besoin | Existant à réutiliser | Nouveau composant proposé |
| --- | --- | --- |
| Tiroir d'inspection | `Sheet`, `Tabs`, `Badge` | `InspectionSheet` |
| Confirmation destructive | `AppConfirmDialog` | — |
| Recherche et commandes | `CommandPalette`, `useAppShortcuts` | — |
| Écran distant | `ScreenView` | `SessionHud`, `ScreenWorkspace` |
| Ticket SSH | `TicketPanel` (portail) | À déplacer dans un paquet partagé |
| Ressources | tableaux et champs de `@openbastion/ui` | `ResourceCard`, `FavoriteToggle`, `ResumeStrip` |
| Authentification | `AuthFlow`, `EnrollWizard` | Étapes détaillées de l'assistant |

### 4.3 États et erreurs communs à tous les écrans

| Cas | Comportement attendu |
| --- | --- |
| Chargement | Squelette ; les actions dépendantes sont désactivées |
| Vide | Phrase explicite et action utile ; distinguer « rien » de « rien avec ces filtres » |
| `401` | Session expirée : retour à la connexion, destination conservée |
| `403` | « Vous n'avez pas ce droit », sans détail sur la ressource |
| `404` | Introuvable ; revenir à la liste |
| `409` | État changé ailleurs : proposer d'actualiser |
| `422` | Demande ou résultat hors bornes : dire quoi réduire |
| `429` | Afficher le délai `retryAfter` quand il est fourni |
| `503` | Service indisponible (souvent l'audit) : rien n'a été fait, réessai manuel |
| Réponse incertaine | Inviter à vérifier la liste avant de réessayer |

Règles : **un clic = une requête**, bouton désactivé pendant l'envoi, aucune mutation rejouée automatiquement, aucun succès affiché avant la réponse du serveur.

**Permissions.** L'interface masque ou grise par confort. Le serveur décide. Tant que les capacités ne sont pas chargées, les actions restent désactivées.

**Accessibilité.** Navigation clavier complète, focus rendu à l'élément d'origine après fermeture, annonces `aria-live` pour les changements d'état, aucune information portée par la seule couleur.

---

## 5. Routage et multilingue

### 5.1 Règles React Router

* Les routes existantes ne changent ni de nom ni de sens.
* L'état partageable vit dans l'URL (`?protocol=ssh&favorites=1`, `?inspect=<id>`).
* **Jamais** de jeton, de ticket, de secret ni de texte de presse-papiers dans l'URL.
* Une route [Cible] n'est créée qu'avec sa fonction.
* Le jeton reste en mémoire : un nouvel onglet ou un rechargement repasse par la connexion. « Ouvrir dans un nouvel onglet » n'est donc pas transparent.

| Application | Routes à préserver | Ajouts proposés |
| --- | --- | --- |
| Portail (`/portal`) | `/`, `/resources`, `/requests`, `/sessions`, `/approvals`, `/activity`, `/profile`, `/oidc/callback`, repli `*` | `/resources?protocol=&favorites=&q=`, `/requests?account=<id>`, `/sessions?open=<id>` [Interface] ; `/sessions/:sessionId/terminal` [Cible] |
| Admin (`/ui`) | `/overview`, `/access/:view`, `/sessions/:view`, `/infrastructure`, `/audit/:view`, `/security`, `/settings/:view`, `/ui/oidc/callback` | `/sessions/live?inspect=<id>`, `/sessions/live?request=<accountId>` [Interface] ; `/sessions/:sessionId/observe` [Cible] |

Les écrans RDP ouverts doivent vivre **au niveau de la coque**, au-dessus des routes. Sinon, changer de page les démonte et coupe leur flux.

### 5.2 Multilingue (français et anglais)

* Garder les mécanismes en place : `i18next` dans l'Admin UI (français par défaut), catalogue propre FR/EN dans le portail (ADR-0184).
* Aucun texte en dur. Les paquets partagés reçoivent leurs textes de l'application, comme `ScreenView`.
* Nouveaux espaces de clés : `resources.favorites`, `resume`, `hud`, `transfers`, `inspect`, `launch`.
* Les deux catalogues partagent le même typage, pour qu'une clé manquante casse la construction.
* Dates, durées et nombres par `Intl` ; horodatages d'audit en UTC ISO 8601.
* Les erreurs serveur sont traduites à partir de leur code, pas affichées brutes.

---

## 6. `user-portal`

### 6.1 Coque et navigation [Livré, à enrichir]

* La barre latérale garde ses sept destinations. « Mes accès » de la v1 correspond à `/resources`, « Activité récente » à `/activity`, « Favoris » devient un filtre et une section d'accueil.
* Recherche globale par `/` (hors champ de saisie) et `Ctrl/Cmd+K` [Interface]. Quand un écran distant a le focus, **aucun raccourci de la page** ne doit s'exécuter.
* Profil, thème, langue et déconnexion restent à leur place.
* Indicateur réseau permanent (RTT) : [Cible].

### 6.2 Hub de ressources — `/resources`

**Données.** `GET /me/accounts` renvoie `id`, `name`, `protocol`, `approvalRequired` et `truncated`, avec 500 comptes au plus. Il ne donne ni hôte, ni FQDN, ni système, ni état, ni latence, ni tag, ni dernière connexion.

**Contenu** [Interface]
* Recherche par nom, identifiant ou protocole.
* Filtres : Tous, Favoris, SSH, RDP, VNC.
* Vue en tableau (existante) ou en cartes.
* Chaque carte : nom, protocole, mention « sur approbation », étoile de favori, une action principale.

| Situation du compte | Action principale |
| --- | --- |
| Session active | **Reprendre** |
| Demande en attente | **Voir la demande** |
| Aucune | **Demander l'accès** (formulaire prérempli) |

Un « Connecter » en un clic n'est pas proposé : une demande exige une justification et une durée.

**États.** Squelette ; catalogue vide (« Aucun compte ne vous est attribué ») ; aucun résultat (« Effacer les filtres ») ; catalogue tronqué (bandeau : la recherche ne couvre pas tout) ; `401`, `422`, indisponible avec « Réessayer ».

**Permissions.** Le catalogue est filtré par le serveur ; le navigateur n'ajoute aucun droit.

**[Cible]** familles VDI, bases de données, Web et Kubernetes ; état et latence ; redémarrage d'une VM. **[Écarté]** fichier `.rdp` et copie de l'adresse, qui invitent à contourner le proxy.

### 6.3 Favoris [Interface]

* Étoile en bouton à bascule (`aria-pressed`), utilisable au clavier.
* Stockage local, clé versionnée et propre à l'identité ; identifiants de comptes seuls.
* Un favori absent du catalogue est masqué. Il n'est purgé que si le catalogue est complet.
* Stockage refusé : favoris gardés en mémoire, avec une mention « non conservés ».

### 6.4 Reprise rapide — haut de `/` [Interface]

**Données.** `GET /me/sessions?status=active`, complété par les demandes en attente ; noms issus du catalogue.

* Cartes triées par échéance la plus proche : compte, protocole, temps restant (rafraîchi toutes les 30 s).
* SSH : **Obtenir un ticket**. RDP et VNC : **Ouvrir l'écran**. Toujours : **Terminer**, avec confirmation nommant le compte.
* « Reprendre » ouvre une **nouvelle connexion** à une session encore active. L'interface ne promet pas de retrouver l'état du terminal.
* Les états « suspendue » ou « déconnectée » de la v1 n'existent pas. Les états réels sont : en attente, active, expirée, terminée, refusée.
* Vide : une ligne discrète. Erreur : limitée à cette section, le reste de l'accueil reste utilisable.
* Permissions : ses propres sessions seulement.
* L'accueil conserve l'identité, les rôles et les compteurs de comptes existants.

### 6.5 Mes sessions — `/sessions` [Livré, à préserver]

* Filtre par état et pagination par curseur ; une page invalide est rejetée en entier.
* SSH : ticket à usage unique, hôte, port et échéance, affichés dans un panneau qui se ferme à l'expiration. Rien n'est stocké.
* RDP et VNC : écran intégré, fermeture expliquée, aucune réouverture automatique.
* Terminaison avec confirmation en ligne.
* Erreurs : `401`, `403`, `404`, `409`, `429`, `503` selon la table commune.
* Permissions : ses propres sessions ; ticket et écran réservés au demandeur d'une session active.

### 6.6 Écran RDP/VNC

**Cycle** : connexion → écran affiché → fermé, avec la raison → « Rouvrir l'écran » si la session est encore active.

Les raisons de fermeture restent traduites : session terminée, révoquée ou expirée, enregistrement indisponible ou perdu, cible injoignable, certificat inattendu, encodage non pris en charge, rattachement périmé, etc.

#### HUD flottant [Interface]

| Zone | Contenu |
| --- | --- |
| Identité | Compte, protocole, temps restant |
| Sécurité | Mention **Enregistrée**, visible même HUD replié |
| Affichage | Plein écran (API Fullscreen), ajusté ou 1:1 |
| Saisie | Ctrl+Alt+Suppr (RDP), presse-papiers (RDP, selon le compte), pointeur relatif, rendre le clavier |
| Session | Reconnecter, **Fermer l'écran**, **Terminer la session** |

* « Fermer l'écran » laisse la session active. « Terminer » la coupe et demande confirmation. Le prototype portail n'offre qu'un « Déconnecter », sans distinguer les deux.
* Le HUD peut être épinglé. Sinon il se replie après 3 s et revient au survol du bord haut ou au focus clavier.
* Il ne se replie pas si un panneau est ouvert, s'il a le focus ou si l'expiration est proche.
* `Ctrl+Alt+Maj+Échap` rend le clavier : le HUD reste atteignable en mode pointeur relatif.
* Le choix du canal et de la profondeur de couleur peut accompagner l'ouverture. Le portail ne connaît pas le profil du compte : un choix refusé (`403`) doit être expliqué.

#### Multi-sessions [Interface, à valider]

* Un onglet par écran, avec sa propre connexion. Un seul reçoit le clavier.
* Les onglets masqués restent connectés et enregistrés, ce qui est affiché.
* Un onglet masqué n'envoie **aucun redimensionnement** (sa taille mesurée serait faussée).
* Plafond proposé : 4 écrans, pour la mémoire du navigateur.
* La déconnexion du portail ferme tous les écrans.
* Le cookie de rattachement est propre à chaque session, ce qui laisse penser que c'est possible. Un test de bout en bout reste nécessaire.

#### Multi-écrans [Cible]

Le flux porte un seul bureau, redimensionnable de 640 × 480 à 2560 × 1600. Plusieurs moniteurs demandent un ADR. Déplacer la fenêtre sur un autre écran et passer en plein écran reste possible.

#### Télémétrie

* [Interface] Résolution distante, images et octets **reçus par le navigateur**. `ScreenView` devra exposer ces compteurs.
* [Cible] RTT : le protocole n'a pas de message de mesure. Aucun seuil de latence avant cela.
* **[Écarté]** toute valeur estimée, aléatoire ou fixe (le « 60 FPS » du prototype).

#### Redirections et transferts

| Fonction | Statut |
| --- | --- |
| Presse-papiers texte, RDP | [Livré] : selon le compte et le sens, enregistré et audité, limité en taille et en cadence |
| Redimensionnement, RDP | [Livré] |
| Presse-papiers VNC | Absent |
| Audio, disques, imprimantes, SmartCard, USB | [Cible] (la redirection RDPDR n'est que proposée, ADR-0090) |
| Fichiers par l'écran | [Cible] : l'écran dit « Aucun transfert par l'écran » |

Le HUD liste les redirections réellement ouvertes. Il n'a pas d'interrupteur pour ce qui n'existe pas.

La saisie protégée d'un secret reste réservée à l'Admin UI.

### 6.7 SSH

#### Hub SSH [Interface]

Une vue de `/resources` filtrée sur SSH, avec les sessions actives et le panneau de ticket. Ce n'est pas une troisième application. États, erreurs et permissions : ceux de 6.2 et 6.5.

#### Transferts SFTP [Livré avec un client natif]

* Le panneau de ticket propose les commandes `sftp`, `scp` et `rsync` et dit ce qui est enregistré (ADR-0170 et ADR-0082).
* Un explorateur SFTP dans le navigateur est [Cible] : l'envoi depuis le navigateur a été écarté pour l'instant et demande son propre ADR.

#### Terminal web, onglets et split view [Cible]

Aujourd'hui, SSH passe par un client natif avec un ticket. Le futur ADR devra définir :

* un relais WebSocket Gateway vers le proxy SSH, sans connexion directe ;
* le même ticket, la même MFA et le même enregistrement des commandes ;
* un onglet par session, 2 à 4 volets, une connexion par volet ;
* les états : connexion, ouvert, coupé avec raison, expiré ;
* le collage multiligne confirmé et un mode lecteur d'écran.

La **saisie diffusée** à plusieurs serveurs est à écarter au premier lot : une frappe agit sur toute une série de cibles.

#### Snippets [Livré]

Ils sont conservés côté serveur, rattachés à l'identité vérifiée et audités. Le navigateur ne les stocke pas. Un snippet peut contenir un secret saisi volontairement : l'interface l'avertit qu'il ne remplace jamais le Vault. Son insertion place une seule ligne dans le terminal sans envoyer Entrée ; aucune exécution en un clic.

#### Tunnels [Cible, refusés aujourd'hui par conception]

Le proxy SSH n'accepte que le premier canal `session` : `direct-tcpip` et le transfert de port sont rejetés. Les ouvrir demanderait une politique par compte, une traçabilité et un ADR. L'interface n'affiche rien.

#### Jump Host

* Le proxy SSH d'OpenBastion **est** le bastion. L'utilisateur ne configure pas de `ProxyJump` [Écarté].
* L'accès à un réseau isolé relève de l'agent réseau (ADR-0103 et 0105, proposés) [Cible].
* Agent forwarding et hôte saisi à la main : [Écarté].

### 6.8 Autres écrans [Livré, à préserver]

| Écran | Comportements et états | Permissions |
| --- | --- | --- |
| `/requests` | Accordée, en attente, refusée d'emblée ; réponse incertaine : vérifier avant de renvoyer | Comptes de son catalogue ; pas de Break-Glass dans le portail |
| `/approvals` ([écran 14](ecrans/14-portail-approbations.md)) | Décider avec confirmation ; `409` si déjà décidé | Approbateurs ; le serveur refuse ce qui n'est pas permis |
| `/activity` | Historique personnel | Ses propres événements |
| `/profile` | Clés (renommer), appareils de confiance (révoquer), codes de récupération si activés | Son propre compte |

---

## 7. Authentification — assistant WebAuthn/FIDO2

### 7.1 Parcours en 4 étapes [Interface]

| Étape | Contenu | États et erreurs |
| --- | --- | --- |
| **1. Préparer** | Expliquer, vérifier la prise en charge du navigateur, saisir le code d'enrôlement de l'administrateur | Navigateur ou origine non pris en charge ; code refusé ; trop d'essais |
| **2. Enregistrer** | `navigator.credentials.create` avec les options **du serveur** | Attente du geste, annulation, délai dépassé, clé déjà enregistrée |
| **3. Nommer** | Nom parlant, **facultatif**, envoyé avec l'enregistrement (ADR-0175) ; sans nom, le type et la date sont affichés | Nom hors bornes : `400` ; défi serveur expiré (5 min à la connexion, saisie du nom comprise) : recommencer. Rien n'est créé |
| **4. Confirmer** | Clé listée ; proposer une clé de secours | Échec serveur : rien n'est annoncé comme enregistré |

* Une clé de secours demande la clé actuelle **et** un code d'administrateur.
* Les codes de récupération, quand ils sont activés, viennent du serveur et ne sont montrés qu'une fois.
* L'assistant vit dans `@openbastion/auth-ui` pour les deux applications.
* La MFA est vérifiée à la connexion. L'interface ne présente pas une clé comme protégeant chaque action.

### 7.2 Gestion des clés

| Action | Statut |
| --- | --- |
| Lister et renommer | [Livré] |
| Ajouter une clé de secours | [Livré] dans le parcours de connexion |
| Révoquer sa propre clé | [Cible] : aujourd'hui, c'est l'administrateur |
| Tester une clé, portée ou rôle par clé, AAGUID | [Cible] |
| Choisir `attestation`, `userVerification` ou `residentKey` | [Écarté] : politique du serveur |
| Défi hexadécimal affiché et simulateur de réponse | [Écarté] en production |

L'étape 1 de la v1 (choix de portée) et son étape 2 (simulateur) sont retirées pour ces raisons.

---

## 8. `admin-ui`

### 8.1 Coque [Livré]

Navigation, favoris de destinations, thème, densité, onglet par défaut, `Alt+Maj+1` à `6` et palette `Ctrl/Cmd+K` sont conservés.

**Défaut à corriger en priorité.** Quand l'écran distant a le focus, les raccourcis globaux s'exécutent quand même. Un test automatisé avec le vrai `ScreenViewer` et le vrai `useAppShortcuts` le montre : `Ctrl+K` et `Alt+Maj+2` sont envoyés à la cible **et** déclenchent la palette et le changement de destination. Dans l'application, ce changement quitterait la page de l'écran. Le test porte sur les composants (jsdom), pas sur un navigateur réel.

Correction proposée : le raccourci global ignore les événements venant de l'écran distant (ou déjà traités), avec un test de non-régression.

### 8.2 Vue d'ensemble — `/overview`

* [Livré] Indicateurs et table issus de l'API publique. Chaque carte a ses propres états : une erreur n'affecte pas les autres.
* [Interface] Carte des alertes de session, pour qui peut les lire.
* [Cible] Compteur temps réel du parc, latence, pertes, débit, santé des passerelles, flux d'événements, courbes.
* Une carte sans source dit ce qui manque. Elle n'affiche jamais zéro à la place d'une donnée absente.

### 8.3 Sessions — `/sessions/:view`

Les vues `live`, `mine`, `history`, `recordings`, `alerts` et `reviews` sont conservées.

#### Liste des sessions actives [Interface]

La route des sessions (`GET /sessions`) ne liste pas les sessions actives. La recherche `GET /sessions/search?status=active` peut donner **les sessions que l'appelant a le droit de lire**.

* Titre honnête : « Sessions actives que vous pouvez consulter ».
* Colonnes : demandeur, compte cible, protocole, statut, échéance, Break-Glass, ticket. Le contrat ne donne que des identifiants pour le demandeur et le compte (§11).
* Fenêtre de dates obligatoire (31 jours au plus), 50 résultats par page au plus. Une page peut en contenir moins : « Suite » reste proposé tant que le serveur l'indique.
* **Actualisation manuelle** : chaque lecture accordée par une politique est auditée.
* `503` si l'audit est indisponible : aucune ligne n'est montrée.
* Actions : Inspecter ; Terminer avec `sessions.terminate` ou en tant que demandeur.
* Pas de colonne latence, FPS, inactivité ni IP source.
* [Cible] Verrouiller, déconnecter sans terminer, mise à jour en direct.

#### Autres vues de sessions [Livré, à préserver]

| Vue | Comportement | Droit |
| --- | --- | --- |
| `mine` | Ses sessions ; en ouvrir une renvoie vers `live` | Les siennes |
| `history` | Recherche filtrée et paginée | Sessions lisibles, lectures par politique auditées |
| `recordings` | Rejeu des commandes et de la vidéo | `recordings.read`, sinon vue absente |
| `alerts` | Alertes de session et acquittement | Contrôlé par le serveur (`session-alerts`) |
| `reviews` | Revue des Break-Glass | `sessions.reviewBreakGlass`, sinon vue absente |
| `commands` | Commandes SSH à approuver (ADR-0228) | `sessions.reviewCommands`, sinon vue absente |

Chargement, vide et erreurs suivent la table 4.3.

### 8.4 Inspection Drawer [Interface]

**Ouverture** : « Inspecter » ou `Entrée` sur une ligne. **Fermeture** : `Échap`, avec retour du focus. L'en-tête porte l'identifiant copiable et le statut.

| Onglet | Contenu | Condition |
| --- | --- | --- |
| **Résumé** | Compte cible, protocole, demandeur, justification, ticket, échéance, décision | Droit de lire la session |
| **Activité** | Commandes et événements enregistrés, lien vers le rejeu | `recordings.read` |
| **Contrôle** | Ouvrir son écran, saisir un secret, terminer (pied fixe) | Demandeur ou capacité correspondante |
| **Sécurité** | Approbation, Break-Glass et sa revue, lien vers les alertes | Selon capacités |

* Une seule lecture à l'ouverture, actualisation sur demande, car les lectures sont auditées.
* L'activité est un **instantané** daté, jamais présenté comme un flux en direct.
* États : chargement, `403` (« ce refus est inscrit à l'audit »), `404`, `503`, enregistrement vide.
* Le lien « Voir dans le journal d'audit » attend la route d'audit (voir 8.9).
* [Cible] Télémétrie, politiques effectives résolues, `correlation_id`, tiroir utilisateur.

### 8.5 Shadow et Take-Over [Cible]

Aucune capacité d'observation ni de prise de contrôle n'a été trouvée côté serveur. **Aucun bouton en production.**

| Mode | Principe |
| --- | --- |
| **Shadow** | Lecture seule, aucune entrée injectée |
| **Contrôle partagé** | Administrateur et utilisateur agissent, chaque entrée attribuée |
| **Contrôle exclusif** | Entrées de l'utilisateur suspendues, retour du contrôle explicite |

L'ADR devra garantir :

* des politiques distinctes pour observer et pour prendre la main ;
* le step-up MFA, un motif et un ticket obligatoires, une durée maximale ;
* le consentement ou la notification de l'utilisateur ;
* un audit écrit **avant** l'effet, avec refus si l'audit est indisponible ;
* l'enregistrement maintenu pendant toute l'intervention.

**États de l'interface** : demande envoyée → attente du consentement → refusé ou expiré, ou observation → contrôle → restitution → fin.

L'interface n'annonce jamais « contrôle obtenu » avant la confirmation du serveur. Côté utilisateur, la bannière indique le mode, l'administrateur et le motif ; elle **ne peut pas être masquée**.

### 8.6 Admin Session Launch

#### Version réalisable [Interface]

1. Depuis une ressource (`/access/resources`) ou un compte : **Demander une session**.
2. Le formulaire existant s'ouvre avec le compte et le protocole présélectionnés : justification, durée (480 minutes au plus), ticket.
3. Le serveur décide : accordée, en attente ou refusée.
4. L'administrateur, **demandeur**, ouvre son écran (RDP, VNC) ou obtient un ticket (SSH).

| Point | Détail |
| --- | --- |
| Droit | `sessions.create` ; le serveur reste juge |
| SSH | Ajouter à l'Admin UI le panneau de ticket du portail |
| Break-Glass | Le guide utilisateur le dit disponible dans l'Admin UI, mais le formulaire n'envoie pas `breakGlass`. **Décision : corriger**, avec le champ de la maquette 07, réservé au droit `sessions.breakglass` |
| Erreurs | Validation par champ, double envoi bloqué (déjà en place), table commune |

#### [Cible]

Identité `ephemeral_admin`, profil de base `ro` ou `rw`, ouverture au nom d'un tiers, badge « Admin-Initiated » (la session n'a pas ce champ), mode maintenance, pools VDI.

### 8.7 Inventaire — `/access` et `/infrastructure`

* [Livré] Ressources et comptes comme points d'accès : adresse, protocole, approbation, état du compte.
* Droits par vue : `resources` et `accounts` (`accounts.list`), `policies` (`policies.create` ou `policies.read`), `requests` (`sessions.approve`), `hierarchy` (`approvalHierarchy.*`), `users` (`users.read`). Une vue sans droit est absente. États et erreurs : table 4.3.
* [Cible] Santé, charge, passerelles, maintenance et drainage, bases de données, Kubernetes, équipements.
* « Tester la connectivité » et « ouvrir une session directe » ne sont pas proposés. Le navigateur ne joint jamais une cible.

### 8.8 Utilisateurs, groupes et politiques

* **Utilisateurs** [Livré] : `/access/users` (`users.read`, ADR-0229) : chercher, créer, rôles, désactiver, réactiver, code d'activation. **Groupes** : pas de groupes locaux (ADR-0229, point 14).
* **Politiques** [Livré] : lister, expliquer une décision (« Pourquoi cet accès ? »), essayer avant de créer, créer (`name`, `role`, `resourcePattern`, `actionPattern`, `effect`) (ADR-0225) avec un second facteur pour une autorisation (ADR-0232), retirer avec un motif, et un second facteur pour un refus (ADR-0231). La modification ne figure pas dans le contrat.
* [Cible] Matrice à priorités, conditions horaires et IP, DLP, délai d'inactivité, quotas.
* [Cible] Simulateur « qui est affecté ? » et aperçu avant publication. La règle affichée devra être celle du moteur, calculée par le serveur.

### 8.9 Audit — `/audit/:view`

* [Livré] Rapport d'activité privilégiée. L'onglet Preuves renvoie aux enregistrements ; l'onglet Rétention indique que la durée n'est pas exposée.
* Le journal montre les événements réels depuis le 23 décembre 2026 (ADR-0212) : période, action, acteur, détail signé.
* Filtres cibles : période, type, acteur, résultat ; détail structuré ; export JSON ou CSV selon les droits.

Nomenclature d'événements proposée en v1, à aligner sur les noms déjà émis :

| Action future | `event_type` proposé | Détails attendus |
| --- | --- | --- |
| Observation | `session.shadow.start` / `.end` | motif, consentement, durée |
| Prise en main | `session.takeover.start` / `.end` | mode, motif, consentement, durée |
| Session administrative | `session.admin_launch.start` | type de cible, protocole, identité, motif, enregistrement |

### 8.10 Sécurité, paramètres et profil

* [Livré] Posture des comptes, paramètres, préférences de thème, densité et langue.
* [Cible] Statut de disponibilité, IP source affichée, changement de tenant, renouvellement de certificat, préférences RDP globales par utilisateur.
* Le réglage d'écran RDP se fait **par compte** (ADR-0132) ; l'opérateur choisit dans ces limites. Il ne devient pas une préférence globale.

---

## 9. Lots de livraison

| Lot | Contenu | Serveur |
| --- | --- | --- |
| **0** | Correction du clavier (8.1), décisions D1 à D3, tokens, retrait des simulations | Non |
| **1** | Portail : hub, favoris, reprise rapide | Non |
| **2** | HUD, plein écran, compteurs reçus, puis multi-sessions après test | Non |
| **3** | Admin : liste lisible, Inspection Drawer, demande depuis une ressource, ticket SSH, Break-Glass | À confirmer pour Break-Glass |
| **4** | Assistant WebAuthn : étapes, états et erreurs | Non |
| **5** | Un ADR par capacité | Oui |

Les ADR rédigés sont listés dans le [README](README.md#adr).

**Ordre suggéré pour les ADR** : route d'audit → terminal web SSH → Shadow en lecture seule → Take-Over → RTT → SFTP navigateur → redirections RDP → multi-écrans. Les tunnels seulement si le besoin est confirmé.

## 10. Critères d'acceptation

* Aucune valeur simulée ni fonction [Cible] visible dans une construction de production.
* Le navigateur n'appelle que la Gateway, en même origine.
* `make ui-tokens-test` passe ; contrastes vérifiés dans les deux thèmes.
* Catalogues FR et EN complets.
* Parcours complets au clavier seul, y compris sortie de l'écran distant.
* Chaque erreur de la table 4.3 a un test sur les écrans concernés.
* Aucun ticket, jeton ou secret dans l'URL ou le stockage local.
* Parcours de bout en bout avec une Gateway réelle ; routes existantes inchangées.

## 11. Écarts constatés après la validation

Relevés dans le code au commit `b68f1d8`, en rédigeant les spécifications. Les images validées ne sont pas modifiées : les spécifications suivent le contrat réel.

| Maquettes | L'image montre | Contrat actuel | Conséquence |
| --- | --- | --- | --- |
| 05, 06, 12, 13 | Le nom du demandeur (`camille.martin`) | `requestedBy` est un identifiant ; la résolution est définie par une projection Gateway bornée et auditée, sous permission dédiée ([ADR-0214](../../adr/0214-les-demandeurs-de-session-sont-resolus-par-une-lecture-d-annuaire-bornee-et-auditee.md)) | Afficher `displayName` si la résolution est autorisée et disponible ; sinon afficher l'identifiant stable |
| 05, 06, 12, 13 | Le nom de la cible | La réponse porte `privilegedAccountId`. OpenAPI décrit aussi `targetHost`, que le Session Broker n'envoie pas | Résoudre le nom par `GET /vault/accounts` avec le droit `accounts.list`, sinon afficher l'identifiant |
| 06, 13 | L'heure de la demande | OpenAPI décrit `createdAt`, que le Session Broker n'envoie pas | Retirer la ligne tant que le champ n'est pas servi |
| 05 | La liste des sessions actives seule | La vue `live` a déjà la file des demandes en attente, une recherche par identifiant et un panneau de détail | Ils restent ; la liste s'ajoute |
| 05 | Une recherche « Demandeur ou compte » | `q` cherche une sous-chaîne dans le demandeur, le compte, la justification et le ticket, sur les valeurs stockées | Un nom de personne ne donne rien : libeller « Identifiant, justification ou ticket » |

La colonne « Début » de l'historique de l'Admin UI lit `createdAt` : tant que le champ n'est pas servi, elle affiche « — ».

**Mise à jour du 19 décembre 2026.** Le Session Broker sert désormais `createdAt` : la ligne « Créée le » du tiroir et la colonne « Début » de l'historique l'affichent, la consigne de la troisième ligne est levée. Les maquettes ont été redessinées en SVG (proposition v3) pour montrer l'état livré ; les fonctions encore [Cible] y sont marquées comme telles. La comparaison avec les écrans livrés est dans [conformite.md](conformite.md). Le texte des sections 6.2 à 6.4 reste celui de la proposition : l'écran livré filtre par une liste de protocoles et une case Favoris (sans pastilles), nomme l'action de reprise « Se connecter », « Obtenir un ticket » ou « Ouvrir l'écran », et n'a pas de `Ctrl/Cmd+K` dans le portail.
