# Modèle de menace du Security Agent

**Portée** : la conception d'[ADR-0251](../adr/0251-le-security-agent-dit-qui-entre-sur-un-hote-sans-passer-par-le-bastion.md), revue le 1ᵉʳ janvier 2027 sur sa conception, puis le même jour **sur le code des incréments (a) à (e)**. L'agent des sites isolés a le sien : [`threat-model-agents.md`](threat-model-agents.md).

## Ce qui est protégé

Les données personnelles et les secrets qui traînent dans le journal d'un hôte ; la confiance dans l'alerte « hors du bastion » ; la chaîne d'audit ; les contrôles du PAM, qui ne doivent pas dépendre de l'agent.

## Qui attaque

| | Ce qu'il peut déjà | Ce que la conception lui refuse |
|---|---|---|
| **Inconnu sur le réseau** | Joindre le port public, tenter une connexion SSH sur l'hôte | Écrire une observation ; cacher sa connexion par le nom qu'il tape |
| **Utilisateur de l'hôte, sans privilège** | Écrire n'importe quelle ligne dans le journal, le remplir | Passer pour `sshd` ; faire perdre des entrées sans que cela se voie |
| **Root de l'hôte**, administrateur de Windows | **Tout sur l'hôte** : mentir, se taire, prendre la clé | Parler d'une autre machine ; toucher à la chaîne d'audit ; se taire sans que cela se voie |
| **Host Telemetry compromis** | Lire et fausser les observations | Commander un agent ; lire un secret du Vault ; écrire un `session.*` |
| **Administrateur d'OpenBastion** | Déclarer, révoquer | Effacer des observations avant leur terme ; lire sans trace |

## Frontières

| | De | Vers | Ce qui la tient |
|---|---|---|---|
| F1 | Programmes de l'hôte | Agent, par le journal | Ce que le système dit de l'émetteur, jamais le texte seul : `_UID` et `_EXE` de journald, `UserID` de Windows, `userID` et `processImagePath` de macOS |
| F2 | Agent | Port public de Host Telemetry | TLS 1.3, clé enregistrée ou jeton, tailles et débit bornés |
| F3 | Host Telemetry | Agent | Identité `host-telemetry` ; la réponse est un accusé, aucun ordre n'existe |
| F4 | Host Telemetry | Audit Service | Identité mTLS ; seuls les noms `host.*` |
| F7 | Host Telemetry | Session Broker | Identité mTLS, une seule route ; elle répond oui, ou pourquoi non, et ne change rien |
| F5 | Gateway | Host Telemetry | mTLS et règle par route ; Authorization décide, l'audit précède |
| F6 | Assistant des clés | Agent | Un fichier local, lisible de son seul groupe ; des empreintes de clés publiques, rien d'autre |
| F8 | Assistant du journal, macOS, sous root | Agent | Un tube, à sens unique : root lance `/usr/bin/log` avec des arguments fixes, et le compte de l'agent lit ce qu'il écrit |

## Menaces

La dernière colonne nomme l'essai. « Vraie machine » : `TestRealHost`, sur de vrais systemd, `sshd` et `sudo` (`make test-security-agent`, et en CI). « Vrai Windows », « vrai Mac » : `TestRealWindows`, `TestRealMac`, en CI. **Mesuré** : l'attaque a été jouée sur de vrais programmes le 1ᵉʳ janvier 2027.

| ID | Attaque | Protection | Essai |
|---|---|---|---|
| **S1** | Se faire passer pour un agent | Seule une clé du registre est admise, contrôlée à chaque connexion, sans reprise de session TLS | `TestPublicPort_OnlyARegisteredKeyOpensALink`, `TestTheAgentsPortAnswersNothingElse`, et sur processus réels |
| **S2** | Rejouer ou deviner un jeton d'enrôlement | 256 bits, une fois, 10 minutes, gardé haché | `TestPostgresStore` (usages simultanés, échéance) ; jeton resservi sur processus réels |
| **S3** | Se faire passer pour Host Telemetry | L'agent exige cette identité ; un autre service de l'installation est refusé | `TestPorts_AnAgentOfOneKindOpensNothingAtTheOther` : Agent Control, sous le protocole de Host Telemetry, est refusé |
| **S4** | Un hôte parle d'un autre | L'hôte vient de la clé ; un hôte nommé dans le corps est refusé | `TestDecode_IsStrictAndBounded` (un hôte nommé refuse le lot) ; sur processus réels |
| **T1** | `logger -t sshd` annonce une connexion. **Mesuré : accepté par le journal** | Le programme et le compte de l'émetteur | Vraie machine : vrai `logger`, vrai journald |
| **T2** | Un utilisateur lance son propre `sshd`. **Mesuré : bon programme, bon format, numéro de session inventé** | `sshd` n'est cru que sous le compte 0 ; le Broker confirme le numéro | Vraie machine : vrai `sshd` d'un utilisateur, avec un numéro inventé. Numéro inconnu, d'un autre hôte, d'un autre compte, d'une session finie ou refusée : `TestRecogniseLogin`, et sur processus réels avec de vraies sessions |
| **T7** | Une connexion directe se donne l'adresse, ou le numéro, d'OpenBastion | Un numéro est jugé seul : faux, l'adresse ne le sauve pas. Un réseau d'OpenBastion trop large arrête le service. Une machine qui partage l'adresse reste crue (ci-dessous) | `TestWhereALoginCameFrom`, `TestParseBastion` |
| **T8** | Couper le Session Broker pour qu'une connexion ne soit jamais jugée | Elle reste « en attente », visible, et se juge à son retour ; les autres alertes n'attendent pas | Broker suspendu puis repris, sur processus réels |
| **T9** | Un utilisateur cache une clé qu'il ajoute en rendant un de ses fichiers illisible ou trop long | Ce qui se lit est toujours dit, et le compte est nommé (`watch.stopped`) | `TestAuthorizedKeys_GivesFingerprintsAndNothingElse`, `TestWatch_TheKeysOfTheHelper` ; vraie machine |
| **T10** | Un utilisateur de Windows écrit dans le journal d'OpenSSH. **Mesuré : ce journal l'accepte de n'importe qui** | Seule compte une entrée que le système a écrite ; les autres sont comptées | Vrai Windows ; `eventlog_test.go` |
| **T11** | Un utilisateur de macOS annonce une connexion, par `logger` ou son propre `sshd` | Le programme, et le compte 0 ; les lignes non prouvées sont bornées à 60 par minute | Vrai Mac ; `spool_test.go` |
| **T3** | Le nom tapé contient `from 10.0.0.1 port 22`. **Mesuré** | La ligne est lue depuis la fin ; une ligne ambiguë est comptée, pas devinée | `TestReadSSH`, fuzz de chaque lecture, et vraie machine |
| **T4** | Forger une ligne par un caractère de contrôle | Champs bornés, caractères de contrôle refusés | `TestEvent_WhatIsNotOneIsRefusedWithoutBeingRepeated` |
| **T5** | Rejouer un vieux lot, ou cloner la machine | Numéros qui se suivent ; même numéro et autre contenu signalés | `TestPostgresStore`, `TestAgent_ACentreThatDisagrees`, et sur processus réels |
| **T6** | Remettre en place la date d'un fichier modifié. **Mesuré** | La date de changement d'état, qu'un programme ne choisit pas. Root peut reculer l'horloge | `TestWatch_ADatePutBackIsSeen` ; `/etc/sudoers` sur la vraie machine |
| **R1** | Nier avoir lu la télémétrie de quelqu'un | L'audit précède la réponse ; sans lui, rien n'est rendu | `TestWithoutTheAuditNothingIsDone`, et sur processus réels, audit arrêté |
| **R2** | Faire passer une observation pour une preuve | Base séparée, `source: host-agent`, `said_by: agent` dans les alertes | `TestHTTP_HostTelemetryWritesHostEventsOnly` |
| **I1** | Un mot de passe tapé à la place du nom. **Mesuré : il est dans le journal** | Un nom qui n'existe pas sur l'hôte ne part jamais | Vraie machine : le mot de passe est cherché dans ce que le centre a reçu ; `TestAgent_ItsPositionHoldsNothingOfWhatItRead` |
| **I2** | Un secret en argument de `sudo`. **Mesuré** | Seul le chemin du programme part | Même recherche, et `TestReadSudo` |
| **I3** | Lire sans droit qui s'est connecté où | Droit dédié, donné à aucun rôle d'office | `TestTheRightsAreApart`, et sur processus réels |
| **I4** | Le centre demande à l'agent un fichier choisi | Aucune réponse ne demande quoi que ce soit ; la liste est dans le programme | Par construction : l'agent ne lit d'une réponse que ce qui est gardé. Liste unique dans `watch.go` |
| **I5** | L'assistant privilégié sert à lire `/etc/shadow` | Pas de réseau, aucune entrée, seulement des empreintes de clés publiques ; `/etc/shadow` hors de sa portée ; éteint par défaut | Vraie machine : un lien de `authorized_keys2` vers `/etc/shadow` ne rend rien ; l'unité n'a qu'une capacité, ni réseau, ni écriture. `FuzzFingerprint` |
| **D1** | Saturer le port public | Connexions non reconnues bornées, en tout et par adresse ; délais courts | `TestThePublicPortIsBounded` |
| **D2** | Un agent envoie sans fin | Lots et débit bornés, `429` | `TestPostgresStore` (budget épuisé puis rendu), `TestThePublicPortIsBounded` (`429`) |
| **D3** | Une attaque par mots de passe remplit la base | Échecs groupés par minute, compte et adresse | `TestAgent_TenThousandFailuresAreAFewEvents` ; 30 001 échecs sur la vraie machine |
| **D4** | Remplir le journal pour effacer une connexion. **Mesuré : 128 Mio en 4,3 s, et la reprise ne dit rien** | La première entrée relue est comparée au repère ; `collection.lost` | Vraie machine : entrées effacées pendant un arrêt ; `TestAgent_AnErasedJournalIsSaid` |
| **D7** | Aveugler Windows : effacer son journal, ou faire cesser l'inscription des connexions | Les deux sont inscrits par Windows avant de prendre effet, et dits : `collection.lost`, `watch.stopped` | Vrai Windows, les deux gestes |
| **D8** | Arrêter l'assistant du journal, sous macOS. **Il faut être root** | Il note qu'il vit toutes les 10 secondes ; plus d'une minute sans lui est dite | Vrai Mac ; `spool_test.go` |
| **D5** | Couper l'agent, ou son réseau | `host.agent_silent` après 5 minutes ; les sessions continuent | `TestPostgresStore` et sur processus réels ; pour les sessions, voir E3 |
| **D6** | Noyer l'équipe sous de fausses alertes | Une alerte par hôte toutes les 10 minutes, avec le nombre ; ce qu'un hôte fait demander au Broker est borné | `TestPostgresStore` (première aussitôt, suite groupée et comptée) |
| **I6** | Host Telemetry compromis interroge le Broker sur des sessions | La réponse ne rend rien de la session ; un numéro a 64 bits tirés au hasard | `TestRecogniseLogin_RefusesWhatIsNotALogin`, `TestCallerRules` du Broker |
| **E1** | Une faille de lecture dans l'agent donne l'hôte | Compte sans capacité, système de fichiers en lecture seule, aucun port, rien d'exécuté que `journalctl` | Vraie machine : l'unité installée tourne sans capacité, lit le journal et rien de plus. Vrai Windows : compte virtuel, un seul privilège, aucune écoute. Vrai Mac : compte sans privilège, aucune écoute |
| **E4** | Une faille dans l'assistant du journal de macOS donne root | Root ne lit aucun texte du journal : il relie `/usr/bin/log` à un programme du compte de l'agent, et refuse de démarrer si le dossier est à root | `TestPassSystemLog` ; vrai Mac : qui lit n'est pas root |
| **E2** | La clé de l'agent ouvre une route interne | Elle n'est pas de l'autorité interne | Sur processus réels : la clé de l'agent est refusée au port interne |
| **E3** | Host Telemetry tombe et bloque le PAM | Aucun service du chemin d'une session ne l'appelle | `TestCallerRules_TheGatewayAlone` : aucun proxy, ni le Broker, ni le Vault ne peut l'appeler. Tous les essais de session de la suite tournent sans lui |

## Ce qui reste, même bien fait

- **Root de l'hôte ment sans être vu.** L'agent aide contre l'erreur, le raccourci et l'intrus qui n'est pas encore root. Il ne certifie pas un hôte.
- **Une connexion hors du bastion se voit après coup.** L'empêcher revient au pare-feu de la cible.
- **Entre la connexion et l'envoi, un intrus devenu root peut effacer sa trace.** L'agent envoie aussitôt, ce qui réduit l'intervalle sans le fermer.
- **L'adresse n'est pas une identité.** Sans certificat, une machine qui partage l'adresse du bastion passe pour lui.
- **Une clé d'agent volée** sert à mentir sur cet hôte jusqu'à sa révocation. Deux agents qui envoient sous la même clé se heurtent sur les numéros, et cela se voit.
- **Un utilisateur peut mentir sur lui-même** là où le système lui laisse créer un espace de noms : il y est root, et annonce un `sudo` qu'il n'a pas fait. Le nom reste le sien : journald pose son vrai compte.
- **Une fuite de la base** livre 30 jours d'habitudes de travail : qui, d'où, à quelle heure. Réduire la durée est la seule protection qui reste alors.
