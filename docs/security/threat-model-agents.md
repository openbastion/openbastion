# Modèle de menace des agents de sites isolés

**Portée** : les incréments (a) et (b) d'[ADR-0250](../adr/0250-un-agent-installe-dans-un-site-isole-ouvre-les-connexions-vers-ses-cibles.md), revu sur le code le 31 décembre 2026, puis le 1ᵉʳ janvier 2027 pour (b). Il remplace l'analyse de conception du 14 novembre 2026. Il complète [`threat-model.md`](threat-model.md) ; l'architecture est dans [`../architecture/agent-framework.md`](../architecture/agent-framework.md).

Le Security Agent, accepté le 1ᵉʳ janvier 2027 (ADR-0107, ADR-0110), n'est pas couvert ici : sa conception a sa propre revue, [`threat-model-security-agent.md`](threat-model-security-agent.md).

## Ce qui est protégé

Les secrets des cibles, le contenu des sessions, le réseau du site, l'audit, et la disponibilité des sessions.

## Frontières

| | De | Vers | Ce qui la tient |
|---|---|---|---|
| F1 | Internet | Port public d'Agent Control | TLS 1.3, clé enregistrée ou jeton, connexions bornées |
| F2 | Agent Control | Agent | L'agent n'accepte que l'identité `agent-control` de son installation |
| F3 | Agent | Réseau du site | Liste locale, puis garde d'adresse (ADR-0222) |
| F4 | Services internes | Port interne d'Agent Control | mTLS et règle par route : la Gateway administre, les proxies ouvrent pour une session, le Password Vault pour une rotation ou un compte de base |
| F5 | Proxy ou Vault | Cible, à travers les deux | SSH ou TLS de bout en bout, clé d'hôte ou certificat épinglé, autorité du cluster |

## Menaces

« Preuve » nomme le test qui échoue si l'on retire la protection. Chaque ligne marquée ✔ a eu cette contre-épreuve.

| ID | Attaque | Protection | Preuve |
|---|---|---|---|
| **S1** | Se faire passer pour un agent | Seule une clé du registre ouvre une liaison | ✔ `TestPublicPort_OnlyARegisteredKeyOpensALink` |
| **S2** | Rejouer ou deviner un jeton d'enrôlement | 256 bits, une fois, 10 minutes ; huit usages simultanés n'en font passer qu'un | ✔ `TestPostgresStore`, `TestAnAgentComesIn` |
| **S3** | Se faire passer pour Agent Control, avec le certificat d'un autre service volé | L'agent exige l'identité `agent-control` et le bon protocole | ✔ `TestAgent_AcceptsAgentControlOfItsInstallationOnly` |
| **S4** | Entrer au port interne avec la clé d'un agent | Elle n'est pas de l'autorité interne ; les règles ne nomment aucun agent | ✔ `TestCallerRules_AgentsAndProxiesAdministerNothing` |
| **T1** | Détourner une session vers la même adresse dans un autre site, pour obtenir le secret | Le site est comparé par le Vault, le Broker et le proxy, avant l'envoi du secret | ✔ `TestSite`, `TestProxyClient_TheSite…`, `TestListener_Serve_ASecretOfAnotherSiteIsNotUsed` |
| **T4** | Taper dans un écran le secret d'une machine de même adresse, d'un autre site | Le site est comparé avec l'adresse et l'utilisateur | ✔ `TestSecretInputRegistryRefusesASecretOfAnotherSite` |
| **T5** | Faire changer un mot de passe par le compte d'administration d'un autre site | Le compte de réconciliation est du même site | ✔ `TestSite_ARotationGoesThere` |
| **T2** | Un agent se place entre le proxy et la cible | La clé d'hôte ou le certificat est vérifié par le proxy, à travers le tunnel | Gardes d'ADR-0039, ADR-0048, ADR-0237 et ADR-0238, inchangées |
| **T3** | Forger une ligne de journal par la version annoncée | Caractères de contrôle retirés, longueur bornée | ✔ `TestAnAgentComesIn` |
| **R1** | Ouvrir une connexion sans trace | L'audit précède la demande à l'agent ; sans lui, pas de tunnel | ✔ `TestOpen_IsAuditedBeforeTheAgentIsAsked` |
| **R2** | Faire passer la parole d'un agent pour une preuve | `said_by: agent` ; les octets sont comptés au centre | `TestOpen_WhatTheAgentSaysIsMarkedAsItsWord` |
| **R3** | Un proxy ouvre une connexion hors de toute session, ou le Vault en se disant une session | Le but est obligatoire pour le Vault, refusé aux proxies, et écrit à l'audit | ✔ `TestATunnelOutsideOfASession_IsTheVaultsAlone` |
| **I1** | Lire un secret ou une session depuis l'agent ou Agent Control | Ils ne reçoivent que du SSH ou du TLS, une adresse et un numéro. **Exception** : la demande de ticket Kerberos d'un compte RDP | Le test sur processus réels cherche le secret, le jeton et une commande dans leurs journaux |
| **I2** | Atteindre la boucle locale, les métadonnées d'un nuage | Refusées par l'agent après la résolution du nom, quelle que soit la liste | ✔ `TestDialer_PermitsRefusesMoreAndNeverLess` |
| **D1** | Occuper le port public | 256 connexions non reconnues, 64 par adresse, délais courts | ✔ `TestThePublicPortIsBounded` |
| **D2** | Un agent qui ouvre des liaisons sans fin | 4 en attente par instance, 256 tunnels | ✔ `TestWaitingLinksAreBounded`, `TestTunnelsAreShared…` |
| **E1** | Agent Control compromis explore le site | La liste locale décide, vide elle refuse tout, et le centre ne peut pas la changer | ✔ `TestTunnel_TheSiteDecides` |
| **E2** | Un agent révoqué continue | Coupé tout de suite ici, en 5 s ailleurs ; relu en base à chaque tunnel ; un tunnel en cours d'ouverture n'est pas rendu | ✔ `TestRevocation_CutsLinksAndTunnels`, `TestRevocation_DuringTheOpening` |
| **E3** | Garder les tunnels en coupant la base du registre | Aucun nouveau, et les ouverts tombent après 60 s | ✔ `TestRegisterThatCannotBeRead` |
| **E4** | Un opérateur se donne un site, ou un rôle dans sa requête | La Gateway remplace l'identité ; Authorization décide | `TestSites_AreForwardedUnderTheVerifiedIdentity`, et le test sur processus réels |
| **E6** | Joindre en direct la même adresse quand le site ne répond pas | Aucun repli, contrôleurs Kerberos compris | ✔ `TestThrough`, `TestAScreenOfASiteIsNeverReachedDirectly`, `TestRDPCodec_TheKDCsOfASiteAreReachedThroughIt`, `TestADatabaseOfASite`, `TestTerminal_AClusterOfASite` |
| **E5** | Passer par un site avec une redirection de port SSH | Refusée pour un compte de site | ✔ `TestSSHLocalTunnel_OfASiteIsRefused` |

## Ce qui reste

- **Un agent compromis** voit les adresses et les volumes, peut couper ou retarder, et joint ce que son hôte joint déjà. Il ne lit ni secret ni session, sauf la demande de ticket Kerberos d'un compte RDP, qui permet d'essayer des mots de passe hors ligne.
- **Agent Control compromis** ouvre des connexions vers tout ce que les listes locales permettent, sans secret pour s'y authentifier. Gardez ces listes courtes.
- **Une clé d'agent volée** sert jusqu'à sa révocation. Deux processus avec la même clé sur **la même** instance se voient (`agent.replaced`) ; sur deux instances différentes, non.
- **La racine de l'hôte de l'agent**, ou un administrateur Windows, peut tout sur l'agent, y compris changer la liste.
- **Un programme d'agent remplacé avant l'installation** n'est arrêté que par la comparaison de son empreinte ou de son attestation, faite à la main : il n'est ni signé pour Windows, ni notarisé par Apple.
- **Un répartiteur qui cache l'adresse des sites**, Traefik par exemple, leur fait partager la borne des connexions pas encore reconnues : qui atteint ce port peut alors retarder les nouvelles liaisons de tous les sites. Les liaisons et les tunnels déjà ouverts n'en souffrent pas. Limitez ce port aux adresses de vos sites.
- **Le port public** peut être saturé par beaucoup d'adresses. Les sessions déjà ouvertes continuent, mais aucun agent ne peut plus revenir. Un filtre d'adresses devant lui aide si vos sites ont des adresses fixes.
- **Un autre chemin** vers la cible contourne le bastion : le pare-feu du site doit n'accepter que l'agent.
- **Un compte à mot de passe** n'expose pas ce mot de passe à l'agent tant que la clé d'hôte relevée est la bonne. Relevez-la depuis la cible, pas à travers l'agent.
