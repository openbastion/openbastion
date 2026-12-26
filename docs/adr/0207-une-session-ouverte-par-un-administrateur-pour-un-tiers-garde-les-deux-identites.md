# ADR-0207 — Une session ouverte par un administrateur pour un tiers garde les deux identités

**Statut** `Accepté`, **mis en œuvre** · proposé le 11 décembre 2026, cadré sur le code puis accepté le 24 décembre 2026 par le propriétaire du projet (« Accepter ADR-0207 »), avec les cinq propositions de fin de document. Incréments (a), (b) et (c) mis en œuvre le même jour, preuves sur de vraies cibles le 25 décembre 2026. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)).

**Contexte** — Un administrateur ne peut pas préparer une session pour quelqu'un d'autre : la session appartient toujours à celui dont le jeton l'a demandée. Écran [07](../ui/proposition-ui-ux/ecrans/07-admin-demande-de-session.md).

Relevé dans le code le 24 décembre 2026 :

- **`RequestedBy` dit deux choses à la fois** : qui a demandé, et qui détient la session. 35 lignes le comparent à une autre identité, dans 14 fichiers du Session Broker et de la Gateway. Y mettre l'administrateur sans rien changer d'autre lui donnerait le ticket, l'écran et l'injection de secret.
- **L'audit mentirait.** `session.connect` est écrit au nom de `RequestedBy`, pas de l'appelant. Les proxys SSH et écran reçoivent la même identité : tunnels et entrées clavier seraient attribués à l'administrateur.
- **Les droits de la session viennent des rôles du jeton** qui la crée : accès au compte, presse-papiers, tunnel. Ce seraient ceux de l'administrateur.
- **La réévaluation d'ADR-0223 suit `RequestedBy`** : désactiver le bénéficiaire ne couperait pas sa session.
- **L'approbateur est le N+1 de `RequestedBy`** (ADR-0138). Avec l'administrateur à cette place, son N+1 peut être le bénéficiaire, qui approuverait son propre accès.
- **Une seule session de ce type rend « Mes sessions » illisible** : la Gateway répond `503` et le portail rejette la page entière si `requestedBy` n'est pas la personne connectée.
- **L'annuaire existe désormais** : `GET /directory/users/search` (ADR-0229). La première version de cet ADR disait le contraire.

**Mesuré** par une sonde non livrée, sur les gestionnaires HTTP réels, avec `"onBehalfOf": "usr_bob"` et le jeton de `usr_admin` :

| Appel, aujourd'hui | Résultat |
|---|---|
| `POST /sessions` à la Gateway | `201` ; le champ est relayé au Broker |
| `POST /sessions` au Broker | `201`, session active, `requestedBy: usr_admin` : **le bénéficiaire est ignoré sans erreur** |
| `POST /sessions/on-behalf` à la Gateway | `405`, rien n'est relayé |

Invariants touchés : ADR-0010 (identité prouvée), ADR-0011 et ADR-0067 (une autre personne approuve), ADR-0017 (qui termine), ADR-0019 (qui lit), ADR-0116 (lignes attestées), ADR-0138 (N+1), ADR-0205 et ADR-0206 (observation, prise en main), ADR-0212 (journal), ADR-0223 (réévaluation).

**Décision**

*Deux identités*

1. **`requestedBy` est l'administrateur, `onBehalfOf` le bénéficiaire.** Les deux sont obligatoires pour ces sessions et immuables. Une session ordinaire n'a pas de `onBehalfOf`, et rien ne change pour elle.
2. **Le Broker nomme le *détenteur*** : le bénéficiaire s'il y en a un, sinon le demandeur. Chaque usage de `RequestedBy` est revu et choisit l'un des deux. Le champ Go est renommé pour que le compilateur désigne chaque endroit : un oubli donnerait l'accès à l'administrateur.

   | Usage | Identité |
   |---|---|
   | Connexion, ticket, écran, terminal, SFTP, injection et collage de secret | détenteur seul |
   | Acteur de `session.connect`, identité remise aux proxys | détenteur |
   | Droits à la création, réévaluation (ADR-0223), personne observée ou prise en main | détenteur |
   | « Mes sessions » | détenteur |
   | Lire et terminer | les deux |
   | Plafond des demandes en attente (ADR-0013), budget de la Gateway | administrateur |
   | Interdits d'approbation | les deux |

3. **`on_behalf_of` est couvert par la signature de la ligne** (ADR-0116), dans une nouvelle queue facultative : les lignes existantes restent valables sans être réécrites. L'effacer ou le changer en base rend la ligne inutilisable. Un Broker plus ancien refuse ces lignes, il ne les donne pas à l'administrateur.

*Ouvrir*

4. **Une route à part : `POST /sessions/on-behalf`**, corps `{ targetAccountId, protocol, onBehalfOf, justification, ticket, durationMinutes }`. Un champ de plus dans `POST /sessions` serait ignoré par une version plus ancienne, qui ouvrirait la session à l'administrateur (voir la mesure). `POST /sessions` refuse désormais `onBehalfOf` en `400`.
   - Justification : de 10 caractères à 256 octets, comme en ADR-0224. Ticket : obligatoire même si le compte n'exige pas d'approbation, au format `APPROVAL_TICKET_PATTERN`.
   - Champ inconnu, bénéficiaire égal à l'administrateur : `400`.
5. **Un droit distinct**, vérifié en premier : `session:create-on-behalf` sur `session-on-behalf:account:{id}`. `session:create` ne le donne pas, et l'inverse non plus.
6. **Le bénéficiaire doit déjà avoir le droit d'ouvrir cette session lui-même.** Le Broker lit ses rôles actuels dans Authentication et demande `session:create` pour lui. Presse-papiers et tunnel viennent aussi de ses rôles. L'administrateur prépare un accès, il n'en donne pas.
   - Bénéficiaire inconnu, désactivé ou sans droit : le même `403`, code `beneficiary_not_eligible`. La cause est à l'audit seulement.
   - Authentication ou Authorization muet : `503`, rien n'est créé.
7. **Pas de second facteur redemandé** à l'administrateur, puisqu'aucun droit n'est donné. Le bénéficiaire se connecte avec son propre jeton.
8. **Break-glass refusé** : la route n'a pas ce champ. Une urgence se déclare soi-même.

*Approuver*

9. **Si le compte exige une approbation, c'est le N+1 du bénéficiaire qui décide**, car c'est lui qui répond de cet accès. Ni l'administrateur ni le bénéficiaire ne décident, au Broker comme au Workflow Service, dont le contrat gagne `initiator_user_id`.
   - Si ce N+1 est l'administrateur : refus `409` dès la demande, avec le chemin à suivre. Le bénéficiaire demande, son N+1 approuve, comme aujourd'hui.
   - S'il n'a pas de N+1 déclaré : `409` aussi, `no_approver`. *(Précisé à l'incrément (b) : la demande n'aurait pu être décidée par personne.)*
   - La notification à l'approbateur porte `onBehalfOf` : il doit savoir pour qui il décide.
   - À l'approbation, le droit de l'administrateur et celui du bénéficiaire sont redemandés. Une fois active, la session ne dépend plus que du bénéficiaire.

*Tracer et montrer*

10. **`session.admin_launch_started` est écrit avant la création**, avec les deux identités, le compte et le ticket. Audit muet : `503`, rien n'est créé. Les refus sont écrits sous la même action, avec leur cause, et ne laissent aucune ligne : elle apparaîtrait dans « Mes sessions » du bénéficiaire.
11. **Chaque événement du Broker et du Workflow Service sur ces sessions porte `requested_by` et `on_behalf_of`.** L'acteur reste celui qui agit. Le journal (ADR-0212) passe en version 3 et les sert au détail d'un événement.
12. **Le bénéficiaire voit la session dans « Mes sessions »**, avec le nom de l'administrateur, et peut la terminer sans s'en servir. Le badge « Admin-Initiated » vient de `onBehalfOf`, jamais d'un rôle ; en français, « Ouverte par un administrateur ». *(Précisé à l'incrément (c) : le portail montre l'identifiant de l'administrateur, pas son nom affiché. Lire ce nom demande `directory:users:read`, qu'un utilisateur du portail n'a pas, et le point 13 exclut une nouvelle lecture.)* L'administrateur n'a ni bouton de connexion ni ticket.
13. **Le choix du bénéficiaire réutilise la recherche d'ADR-0229**, avec son droit `directory:user:read`. Aucune nouvelle lecture d'annuaire. Sans ce droit, l'administrateur saisit l'identifiant ; le serveur vérifie la personne dans les deux cas.

*Hors de cet ADR*

14. **L'identité éphémère** (compte créé sur la cible pour la session, puis détruit) **part dans un ADR à elle.** Elle demande un pilote par type de cible, une réconciliation et ADR-0127, encore `Proposé`. Elle vaut aussi pour une session ordinaire. Les exigences déjà posées y seront reprises : profil appliqué par la cible et non seulement affiché, option absente si le pilote ne sait pas créer, appliquer et confirmer la suppression, suppression non confirmée signalée et réconciliée.

```mermaid
sequenceDiagram
    participant A as Administrateur
    participant G as API Gateway
    participant B as Session Broker
    participant U as Authentication
    participant Z as Authorization
    participant J as Audit Service
    participant T as Beneficiaire
    A->>G: POST /sessions/on-behalf (compte, beneficiaire, motif, ticket)
    G->>B: requestedBy et roles tires du jeton
    B->>Z: session:create-on-behalf, pour l'administrateur
    B->>U: beneficiaire actif, roles actuels
    B->>Z: session:create, pour le beneficiaire
    B->>J: session.admin_launch_started, deux identites
    B->>B: ligne signee : active, ou en attente du N+1 du beneficiaire
    B-->>A: session, sans ticket
    T->>G: POST /sessions/{id}/connect
    G->>B: appelant = beneficiaire
    B->>B: droit reverifie (ADR-0223)
    B-->>T: ticket ou ecran
```

**Découpage**, une PR par incrément :

- **(a)** Le détenteur partout : domaine, colonne, signature, contrôles, SQL, identité remise aux proxys, et lecture par la Gateway et le portail. Aucune route n'ouvre encore ce type de session ; les tests écrivent les lignes directement.
- **(b)** La route, le droit, les refus, l'audit, l'approbation par le Workflow Service, le journal en version 3.
- **(c)** Admin UI (formulaire de l'écran 07, badge) et portail. L'Admin UI compare encore `requestedBy` à la personne connectée dans sept écrans de sessions : elle proposerait à l'administrateur de se connecter, ce que le serveur refuse, et masquerait l'observation et la prise en main. Ces comparaisons sont à reprendre avec (b) au plus tard.

L'ordre compte : une Gateway ou un portail d'avant (a) ne sait pas afficher ces sessions.

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Processus réels, SSH et écran : l'administrateur reçoit `403` sur chaque route de rattachement ; le bénéficiaire se connecte ; audit, tunnel et auteurs de la vidéo nomment le bénéficiaire.
- Un corps qui porte `requestedBy`, des rôles ou un détenteur : `400` ou écrasé, jamais suivi.
- `on_behalf_of` effacé ou changé en base : ligne refusée.
- Bénéficiaire désactivé, ou privé de son droit : session coupée. Administrateur désactivé : session active conservée, demande en attente non approuvable.
- Approbation refusée à l'administrateur et au bénéficiaire, par la Gateway et directement au Workflow Service.
- Les trois causes d'inéligibilité donnent la même réponse. Audit arrêté : rien n'est créé.
- Une session ordinaire garde la même signature, octet pour octet.
- Mutations : remplacer « détenteur » par « demandeur » à chaque usage du point 2 doit faire échouer un test.

**Vérifié à l'incrément (a)** (24 décembre 2026, lignes écrites directement en base)

- SSH et huit processus réels, avec PostgreSQL (`on_behalf_flow_test.go`) : `403` à l'administrateur pour le client SSH, le terminal et les fichiers du navigateur ; le cookie du bénéficiaire ne lui donne pas de ticket ; le bénéficiaire se connecte et l'audit le nomme ; son droit retiré, le shell est coupé, et retirer celui de l'administrateur ne coupe rien ; une ligne dont le bénéficiaire a été changé ou effacé ne sert à personne.
- Écran, processus réels : `403` à l'administrateur, rattachement au bénéficiaire. Aucune image n'a circulé.
- Une session ordinaire garde la même signature : empreintes calculées avec le code d'avant.
- Mutations « détenteur » vers « demandeur » et voisines : voir `NOTES_SANDBOX.md`.
- **Reste à prouver** : tunnel et auteurs de la vidéo sur une vraie cible (seule l'identité remise au proxy l'est, en unitaire) ; compte désactivé sur processus réels (en unitaire ici) ; tout ce qui dépend de (b).

**Vérifié à l'incrément (b)** (24 décembre 2026, par la route)

- Dix processus réels avec PostgreSQL (`on_behalf_open_flow_test.go`) : `403` à l'administrateur qui se connecte, avant comme après approbation ; le bénéficiaire ouvre un shell ; le compte de l'administrateur désactivé, le shell reste ouvert après une réévaluation et sa demande en attente n'est plus approuvable.
- Un corps qui porte `requestedBy`, des rôles, un détenteur ou un break-glass : `400`. Les trois causes d'inéligibilité : même réponse. Audit arrêté : `503`, aucune ligne.
- Approbation refusée aux deux par la Gateway et directement au Workflow Service, alors que tous deux ont la politique d'approbation ; le N+1 du bénéficiaire approuve.
- Chaque événement du parcours porte les deux identités, Broker et Workflow Service.
- Mutations : voir `NOTES_SANDBOX.md`.
- **Reste à prouver** : tunnel et auteurs de la vidéo sur une vraie cible.

**Vérifié à l'incrément (c)** (24 décembre 2026)

- Le formulaire de l'écran 07 appelle la route à part et n'y envoie que ses six champs ; sans le droit, il ne change pas. Chaque refus dit quoi faire ; toute autre panne dit que le résultat est inconnu.
- Le badge et la personne sont dans chaque liste et chaque décision de l'Admin UI, et dans le portail. Vu dans un navigateur, large et étroit, sur des réponses simulées.

**Vérifié sur de vraies cibles** (25 décembre 2026), ce qui restait à prouver ci-dessus

- **Tunnel**, avec OpenSSH aux deux bouts (`ssh -N -L` vers un `sshd` sur une adresse privée) : la clé d'hôte lue à travers le tunnel est celle du serveur ; `session.tunnel_opened`, `session.tunnel_closed` et `session.tunnel_refused` nomment le bénéficiaire. Un bénéficiaire sans le droit de tunnel n'en a pas, même si l'administrateur l'a. Terminer la session coupe le tunnel.
- **Auteurs de la vidéo**, sur TigerVNC : l'administrateur ouvre la session, puis en prend la main avec l'accord du bénéficiaire. La relecture attribue à chacun ses seules frappes, sous son identifiant.
- **Bénéficiaire désactivé** : son shell est coupé, sur processus réels.
- Deux mutations par preuve, toutes vues : identité de l'administrateur remise aux proxys ; droit de tunnel lu dans les rôles de l'administrateur, et frappes de l'administrateur attribuées au bénéficiaire.
- **Non rejoué** : les auteurs de la vidéo sur une cible RDP, pour une session ouverte pour un tiers. L'enregistrement des frappes y est le même code.

**Conséquences**

- (+) L'incrément (a) ne change rien pour une session ordinaire : même signature, mêmes réponses.
- (−) **Cela ne donne d'accès à personne.** Pour un prestataire sans droit, il faut d'abord une politique. Le gain est la préparation : compte, durée, motif et ticket déjà remplis.
- (−) Le chef d'équipe d'un bénéficiaire ne peut pas ouvrir pour lui sur un compte à approbation (point 9).
- (−) Un administrateur peut créer des sessions que personne n'a demandées. Elles restent inutilisables par lui, bornées par son budget et visibles du bénéficiaire.
- (−) Avec le droit du point 5, on peut déduire qui a accès au compte, par essais. Chaque essai est audité.
- (−) Celui qui choisit un bénéficiaire dans l'interface doit pouvoir lire tout l'annuaire, rôles compris (ADR-0229).
- (−) Une politique `allow` sur `*` couvre aussitôt la nouvelle ressource.
- (−) `requestedBy` ne veut plus toujours dire « détenteur » pour un client de l'API qui le lit. C'est écrit au contrat.
- (−) Le journal en version 3 répond `503` tant que la Gateway et l'Audit Service n'ont pas la même version, comme pour ADR-0224.
- (−) Le Workflow Service se met à jour avant le Broker : une version plus ancienne ne sait pas dire qui approuverait, et la demande est refusée (`no_approver`).
- (−) L'export SIEM (ADR-0227) ne porte aucun détail : `onBehalfOf` n'y figure pas.
- (−) Le bénéficiaire n'est pas prévenu hors du portail.

**Alternatives envisagées**

- **Le bénéficiaire demande, l'administrateur approuve** : livré aujourd'hui, et suffisant dans la plupart des cas.
- **L'administrateur ouvre et utilise la session d'un autre** : mêle les responsabilités.
- **`requestedBy` reste le détenteur, et un champ `initiatedBy` nomme l'administrateur** : bien moins de code, et un oubli n'ouvre rien. Mais l'audit et l'API diraient que le bénéficiaire a demandé une session qu'il n'a pas demandée. Écarté pour cela ; le renommage et les mutations couvrent le risque.
- **L'administrateur confère l'accès** à un bénéficiaire sans droit : une seule personne contournerait les politiques de compte. Un accès temporaire mérite son propre ADR, avec échéance et approbation.
- **Un champ dans `POST /sessions`** : ignoré en silence par une version plus ancienne.
- **Le N+1 de l'administrateur approuve** : il peut être le bénéficiaire, et ne répond pas de cet accès.

**Décidé par le propriétaire** (24 décembre 2026 : les cinq propositions sont retenues)

1. Le bénéficiaire doit-il déjà avoir le droit d'ouvrir la session lui-même ? *Proposé : oui ; sinon ce droit d'administration contourne les politiques de compte.*
2. L'approbation revient-elle au N+1 du bénéficiaire, avec refus si c'est l'administrateur ? *Proposé : oui.*
3. L'identité éphémère part-elle dans un ADR séparé ? *Proposé : oui ; elle bloquerait tout le reste.*
4. Le break-glass est-il refusé pour un tiers ? *Proposé : oui.*
5. L'administrateur peut-il lire et terminer la session, sans jamais s'y connecter ? *Proposé : oui.*
