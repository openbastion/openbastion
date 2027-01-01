# Modèle de menace du Security Agent

**Portée** : la conception d'[ADR-0251](../adr/0251-le-security-agent-dit-qui-entre-sur-un-hote-sans-passer-par-le-bastion.md), **acceptée, sans code**, revue le 1ᵉʳ janvier 2027. Chaque incrément reprend ce document sur son code. L'agent des sites isolés a le sien : [`threat-model-agents.md`](threat-model-agents.md).

## Ce qui est protégé

Les données personnelles et les secrets qui traînent dans le journal d'un hôte ; la confiance dans l'alerte « hors du bastion » ; la chaîne d'audit ; les contrôles du PAM, qui ne doivent pas dépendre de l'agent.

## Qui attaque

| | Ce qu'il peut déjà | Ce que la conception lui refuse |
|---|---|---|
| **Inconnu sur le réseau** | Joindre le port public, tenter une connexion SSH sur l'hôte | Écrire une observation ; cacher sa connexion par le nom qu'il tape |
| **Utilisateur de l'hôte, sans privilège** | Écrire n'importe quelle ligne dans le journal, le remplir | Passer pour `sshd` ; faire perdre des entrées sans que cela se voie |
| **Root de l'hôte** | **Tout sur l'hôte** : mentir, se taire, prendre la clé | Parler d'une autre machine ; toucher à la chaîne d'audit ; se taire sans que cela se voie |
| **Host Telemetry compromis** | Lire et fausser les observations | Commander un agent ; lire un secret du Vault ; écrire un `session.*` |
| **Administrateur d'OpenBastion** | Déclarer, révoquer | Effacer des observations avant leur terme ; lire sans trace |

## Frontières

| | De | Vers | Ce qui la tient |
|---|---|---|---|
| F1 | Programmes de l'hôte | Agent, par le journal | Les champs que pose journald (`_UID`, `_EXE`), jamais le texte seul |
| F2 | Agent | Port public de Host Telemetry | TLS 1.3, clé enregistrée ou jeton, tailles et débit bornés |
| F3 | Host Telemetry | Agent | Identité `host-telemetry` ; la réponse est un accusé, aucun ordre n'existe |
| F4 | Host Telemetry | Audit Service | Identité mTLS ; seuls les noms `host.*` |
| F5 | Gateway | Host Telemetry | mTLS et règle par route ; Authorization décide, l'audit précède |
| F6 | Assistant privilégié | Agent | Un tube local ; des empreintes de clés publiques, rien d'autre |

## Menaces

« Preuve due » nomme l'essai à écrire, rouge d'abord, et l'incrément qui le doit. **Mesuré** : l'attaque a été jouée sur de vrais programmes le 1ᵉʳ janvier 2027.

| ID | Attaque | Protection | Preuve due |
|---|---|---|---|
| **S1** | Se faire passer pour un agent | Seule une clé du registre est admise, contrôlée à chaque connexion, sans reprise de session TLS | (a) clé inconnue, clé révoquée, certificat de service |
| **S2** | Rejouer ou deviner un jeton d'enrôlement | 256 bits, une fois, 10 minutes, gardé haché | (a) deux usages simultanés, jeton expiré |
| **S3** | Se faire passer pour Host Telemetry | L'agent exige cette identité ; un autre service de l'installation est refusé | (a) certificat d'un autre service |
| **S4** | Un hôte parle d'un autre | L'hôte vient de la clé ; un hôte nommé dans le corps est refusé | (a) lot qui nomme un autre hôte |
| **T1** | `logger -t sshd` annonce une connexion. **Mesuré : accepté par le journal** | Le programme et le compte de l'émetteur | (a) vrai `logger`, vrai journald |
| **T2** | Un utilisateur lance son propre `sshd`. **Mesuré : bon programme, bon format, numéro de session inventé** | `sshd` n'est cru que sous le compte 0 ; le Broker confirme le numéro | (a) vrai `sshd` d'un utilisateur ; (b) numéro inconnu, d'un autre hôte, d'une session finie |
| **T3** | Le nom tapé contient `from 10.0.0.1 port 22`. **Mesuré** | La ligne est lue depuis la fin ; une ligne ambiguë est comptée, pas devinée | (a) fuzz de chaque lecture, avec ce cas |
| **T4** | Forger une ligne par un caractère de contrôle | Champs bornés, caractères de contrôle refusés | (a) |
| **T5** | Rejouer un vieux lot, ou cloner la machine | Numéros qui se suivent ; même numéro et autre contenu signalés | (a) |
| **T6** | Remettre en place la date d'un fichier modifié. **Mesuré** | La date de changement d'état, qu'un programme ne choisit pas. Root peut reculer l'horloge | (c) |
| **R1** | Nier avoir lu la télémétrie de quelqu'un | L'audit précède la réponse ; sans lui, rien n'est rendu | (a) audit en panne |
| **R2** | Faire passer une observation pour une preuve | Base séparée, `source: host-agent`, `said_by: agent` dans les alertes | (a) l'Audit Service refuse `session.started` venant de Host Telemetry |
| **I1** | Un mot de passe tapé à la place du nom. **Mesuré : il est dans le journal** | Un nom qui n'existe pas sur l'hôte ne part jamais | (a) le mot de passe est cherché dans le lot, la base et les journaux |
| **I2** | Un secret en argument de `sudo`. **Mesuré** | Seul le chemin du programme part | (a) même recherche |
| **I3** | Lire sans droit qui s'est connecté où | Droit dédié, donné à aucun rôle d'office | (a) |
| **I4** | Le centre demande à l'agent un fichier choisi | Aucun message ne le permet ; la liste est dans le programme | (c) |
| **I5** | L'assistant privilégié sert à lire `/etc/shadow` | Pas de réseau, aucune entrée, seulement des empreintes de clés ; éteint par défaut | (c) |
| **D1** | Saturer le port public | Connexions non reconnues bornées, en tout et par adresse ; délais courts | (a) |
| **D2** | Un agent envoie sans fin | Lots et débit bornés, `429` | (a) |
| **D3** | Une attaque par mots de passe remplit la base | Échecs groupés par minute, compte et adresse | (a) 10 000 échecs |
| **D4** | Remplir le journal pour effacer une connexion. **Mesuré : 128 Mio en 4,3 s, et la reprise ne dit rien** | La première entrée relue est comparée au repère ; `collection.lost` | (a) vrai journald, entrées effacées |
| **D5** | Couper l'agent, ou son réseau | `host.agent_silent` après 5 minutes ; les sessions continuent | (a) |
| **D6** | Noyer l'équipe sous de fausses alertes | Une alerte par hôte toutes les 10 minutes, avec le nombre | (b) |
| **E1** | Une faille de lecture dans l'agent donne l'hôte | Compte sans capacité, système de fichiers en lecture seule, aucun port, rien d'exécuté que `journalctl` | (a) l'unité installée est relue ; (d) sur une vraie machine |
| **E2** | La clé de l'agent ouvre une route interne | Elle n'est pas de l'autorité interne | (a) |
| **E3** | Host Telemetry tombe et bloque le PAM | Aucun service du chemin d'une session ne l'appelle | (a) session ouverte, service arrêté |

## Ce qui reste, même bien fait

- **Root de l'hôte ment sans être vu.** L'agent aide contre l'erreur, le raccourci et l'intrus qui n'est pas encore root. Il ne certifie pas un hôte.
- **Une connexion hors du bastion se voit après coup.** L'empêcher revient au pare-feu de la cible.
- **Entre la connexion et l'envoi, un intrus devenu root peut effacer sa trace.** L'agent envoie aussitôt, ce qui réduit l'intervalle sans le fermer.
- **L'adresse n'est pas une identité.** Sans certificat, une machine qui partage l'adresse du bastion passe pour lui.
- **Une clé d'agent volée** sert à mentir sur cet hôte jusqu'à sa révocation. Deux agents qui envoient sous la même clé se heurtent sur les numéros, et cela se voit.
- **Une fuite de la base** livre 30 jours d'habitudes de travail : qui, d'où, à quelle heure. Réduire la durée est la seule protection qui reste alors.
