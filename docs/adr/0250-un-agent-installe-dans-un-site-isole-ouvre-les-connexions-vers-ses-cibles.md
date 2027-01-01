# ADR-0250 — Un agent installé dans un site isolé ouvre les connexions vers ses cibles, sans rien voir des secrets

**Statut** `Accepté` · 31 décembre 2026 · accepté par le propriétaire du projet le même jour (« Accepter et commencer »), avec les trois choix recommandés en fin de document. Mise en œuvre : incrément (a) livré, voir l'additif.

**Contexte** — Un proxy d'OpenBastion ne joint que les cibles que son réseau atteint. Pour un site derrière un NAT ou un pare-feu (agence, usine, réseau d'un client, second nuage), il faut aujourd'hui un VPN ou un port ouvert vers le site. L'analyse d'écarts en fait GAP-008.

Neuf ADR décrivent déjà des agents (ADR-0102 à ADR-0110, 14 novembre 2026), avec des messages dans `proto/agent/v1` et un modèle de menace. **Aucun n'est accepté, et rien n'est codé.** Ils précèdent la garde d'adresse (ADR-0222), les bases de données (ADR-0237), Kubernetes (ADR-0238) et le chart (ADR-0241). Celui-ci en reprend la partie réseau, la confronte au code et à des mesures, et la rend livrable. La collecte d'événements sur les hôtes (Security Agent) n'en fait pas partie.

*Relevé dans le code*

- **Aucun secret ne part vers une cible non épinglée.** Le Vault refuse une session ou une rotation sans clé d'hôte (SSH) ou sans certificat (écrans, bases de données) ; un compte Kubernetes porte l'autorité de son cluster. Un intermédiaire sur le chemin ne peut donc pas se faire passer pour la cible.
- **Cinq services ouvrent des connexions vers les cibles** : les quatre proxys, et le Password Vault pour les rotations et les comptes temporaires. Tous passent par `pkg/targetdial` (ADR-0222). C'est le point unique où brancher un autre chemin.
- **« La même cible » veut dire « la même adresse ».** Le compte de réconciliation (`rotation.go`) et le créateur de comptes temporaires (`IsDatabaseCreator`) sont comparés par `TargetHost` seul. Avec deux sites qui ont chacun un `10.0.0.5`, cette comparaison devient fausse.

*Mesuré le 31 décembre 2026 par une sonde non livrée* : lien simulé de 40 ms aller-retour et 50 Mbit/s, file partagée et bornée, tampons TCP de 256 Kio, messages réels de `proto/agent/v1`, deux essais par cas. On tape au clavier pendant que d'autres sessions du même site téléchargent.

| Transport entre le site et OpenBastion | Écho d'une touche, seul | avec 1 téléchargement | avec 3 | Débit sans lien simulé |
|---|---|---|---|---|
| Un flux gRPC qui porte tous les tunnels (ADR-0103) | 41 ms | 133 à 138 ms | 164 ms | 419 Mo/s |
| Un flux gRPC par tunnel, même connexion | 41 ms | 129 à 138 ms | 129 à 130 ms | 400 Mo/s |
| **Une connexion TLS par tunnel** | 41 ms | **56 ms** | **56 ms** | **1 717 Mo/s** |

| Autre essai de la sonde | Résultat |
|---|---|
| Une session dont personne ne lit la sortie, dans le flux unique | **Bloque les autres sessions du site**, sauf à ajouter un contrôle de flux par tunnel. Aucun blocage avec les deux autres transports |
| Connexion TLS en attente | 34 Kio, les deux bouts ensemble (2 000 ouvertes) |
| Fermeture d'un seul sens, qu'un client de base de données ou `rsync` peut utiliser | Conservée par une connexion TLS |
| Clé d'agent retirée du registre, puis reprise de session TLS | **Admise** si la clé est contrôlée par `VerifyPeerCertificate`, refusée par `VerifyConnection` |

**Décision**

*1. Les deux pièces*

1. **`openbastion-agent`**, un binaire installé dans le site. Il n'ouvre **aucun port**, n'exécute aucune commande, ne lit aucun fichier autre que les siens, et ne connaît ni SSH, ni RDP, ni SQL. Il relie des octets.
2. **Agent Control**, un nouveau service, **éteint par défaut**. Il reçoit les agents sur un port public à lui seul, et les demandes des proxys et du Vault sur son écoute interne. Il a sa propre base : sites, agents, clés. Il n'a accès à aucun secret du Vault.
3. **Le proxy garde tout son rôle.** La session SSH, TLS ou RDP va du proxy à la cible, **chiffrée de bout en bout à travers l'agent**. Enregistrement, politiques de commande, durée et révocation ne changent pas.

*2. Un compte désigne son site*

4. **Un compte porte un `site`, choisi à sa création et jamais modifié**, comme son adresse. Vide : connexion directe, comme aujourd'hui.
5. **Le site fait partie de l'identité de la cible.** « La même cible » devient « le même site et la même adresse », pour la réconciliation, les comptes temporaires et l'unicité des noms.
6. **Aucun repli.** Un site injoignable fait échouer la session : jamais d'essai en direct, qui viserait une autre machine à la même adresse. Le proxy reçoit le site du Broker et du Vault, et refuse s'ils diffèrent. Le Broker refuse un proxy qui ne confirme pas le site : une version antérieure l'ignorerait.
7. **Le site est montré partout où l'adresse l'est** : comptes, sessions, audit.

*3. Le lien*

8. **L'agent ouvre à l'avance des connexions TLS 1.3 sortantes, qui attendent.** Quand une session en demande une, elle devient son tunnel, et l'agent en rouvre une autre. **Une connexion, un tunnel** : pas de multiplexage, pas de gRPC, aucune dépendance nouvelle.
9. **Avec plusieurs instances d'Agent Control**, chacune annonce son nom et leur nombre ; l'agent se connecte jusqu'à en avoir en attente sur chacune, y compris derrière un répartiteur. N'importe quelle instance peut alors servir une session.
10. **Bornes** : 4 connexions en attente par instance, 256 tunnels par agent, 8 agents par site, messages de contrôle de 4 Kio, signe de vie toutes les 20 s, 10 s pour ouvrir un tunnel. Les reconnexions attendent de plus en plus longtemps, avec une part de hasard.
11. **Plusieurs agents par site** : Agent Control en prend un qui a une connexion libre. Un agent perdu coupe ses tunnels ; les sessions finissent et ne reprennent pas (ADR-0109).

*4. L'identité de l'agent*

12. **La clé naît sur l'hôte de l'agent et n'en sort pas.** Agent Control retient l'empreinte de sa clé publique. **Pas d'autorité de certification pour les agents** : rien à voler qui permettrait d'en fabriquer, rien à renouveler chaque jour.
13. **Enrôlement** : un administrateur déclare l'agent et reçoit un jeton de 256 bits, valable 10 minutes, à usage unique, gardé haché. L'agent le demande au clavier ou dans un fichier, jamais en argument de commande.
14. **L'agent n'accepte qu'Agent Control** : son certificat doit venir de l'autorité de l'installation, donnée avec le jeton, et porter exactement cette identité.
15. **Les deux écoutes n'ont rien en commun.** Une clé d'agent n'ouvre aucune route interne, et un certificat de service n'est pas un agent. La clé est contrôlée par `VerifyConnection`, sans reprise de session TLS.
16. **Révoquer coupe** : chaque instance relit le registre toutes les 5 s et ferme les connexions d'un agent révoqué, tunnels compris. Registre illisible : aucun nouveau tunnel, et ceux ouverts sont coupés après 60 s.

*5. Ce que l'agent accepte de joindre*

17. **Une liste locale, écrite par l'administrateur du site**, donne les réseaux et les ports permis (`10.20.0.0/16:22,3389`). Vide, elle refuse tout. OpenBastion ne peut ni la lire, ni la modifier : c'est la défense du site contre OpenBastion lui-même.
18. **L'agent résout les noms, puis juge l'adresse sur la connexion qui part**, avec le code de `pkg/targetdial`. Boucle locale, lien local et métadonnées des nuages restent refusés. Le nom d'une machine de site n'existe souvent que dans le DNS du site.
19. **Seuls les proxys et le Vault demandent un tunnel**, par leur identité mTLS. L'agent reçoit une adresse, un port et un numéro sans signification : ni session, ni compte, ni personne.

*6. L'audit d'abord*

20. **Avant d'avoir effet** : site ou agent créé, jeton émis, enrôlement, révocation, et chaque tunnel ouvert, avec sa session ou sa rotation. Sans audit, pas de tunnel (ADR-0008). Fin de tunnel, agent apparu ou perdu, refus de l'agent : écrits aussi.
21. **Ce que dit l'agent n'est pas une preuve.** Un refus ou un compte d'octets venu de lui porte sa provenance (ADR-0110).

*7. L'installation*

22. **Linux d'abord**, amd64 et arm64 : service systemd sans privilège et image de conteneur, signés comme les autres (ADR-0094). **Pas de mise à jour automatique.** Agent Control affiche la version de chaque agent.

*Ce que deviennent les ADR existants*

| ADR | Sort |
|---|---|
| 0102 deux agents séparés, 0106 privilèges minimaux | Acceptés pour l'agent réseau. Le Security Agent reste proposé |
| 0103 tunnel sortant | Principe gardé ; gRPC multiplexé et « IP littérale seulement » remplacés (points 8 et 18) |
| 0104 identité individuelle | Principe et jeton gardés ; autorité dédiée et certificats de 24 h remplacés (point 12) |
| 0105 capacité signée par tunnel | Remplacé par la liste locale (point 17) ; voir la question 3 |
| 0108 binaires signés | Signature gardée ; politique signée et compteur anti-retour non repris |
| 0109 pas de reprise aveugle | Accepté |
| 0107, 0110 télémétrie | Inchangés, proposés, sauf la règle de provenance (point 21) |

**Mise en œuvre**, chaque incrément livré par une PR :

- **(a)** Agent Control, l'agent, l'enrôlement, la révocation, le site d'un compte, et **SSH** : terminal, fichiers, clients natifs. Par l'API. Tout autre protocole refuse un compte qui porte un site.
- **(b)** RDP et VNC, contrôleurs Kerberos compris, bases de données, Kubernetes, rotations et comptes temporaires.
- **(c)** Les écrans de l'Admin UI : sites, agents, enrôlement, révocation, état ; et une alerte quand un site devient injoignable.
- **(d)** Chart Helm, compose, exemple Traefik, paquet Linux, et chaque panne jouée sur k3s à trois nœuds.

**Conséquences**

- (+) Un site isolé s'atteint sans VPN ni port entrant ; il lui faut une sortie vers une adresse et un port.
- (+) Une session garde un écho de 56 ms pendant que d'autres occupent tout le lien, contre 133 à 164 ms (mesuré).
- (+) **Agent compromis** : il voit des adresses, des volumes et du trafic chiffré. Il peut couper, ou joindre ce que son hôte atteint déjà. Il n'obtient ni secret, ni contenu, ni accès à un service d'OpenBastion.
- (+) **Agent Control compromis** : il peut ouvrir des connexions vers les réseaux que chaque site a permis, sans secret pour s'y authentifier. Au-delà de la liste locale, rien.
- (−) **Exception, Kerberos** : la demande de ticket d'un compte RDP passe en clair sur le réseau, comme entre le proxy et le contrôleur aujourd'hui. Qui la capte peut essayer des mots de passe hors ligne. Un mot de passe long et généré par le Vault y répond.
- (−) Un service, une base et un port public de plus. Ce port reçoit n'importe qui avant de contrôler la clé : débit et attente y sont bornés, sa disponibilité reste une cible.
- (−) Agent Control arrêté, toutes les sessions des sites se coupent.
- (−) La liste locale se modifie sur place, dans chaque site.
- (−) Une clé d'agent volée sert jusqu'à sa révocation. Deux agents avec la même clé se remplacent l'un l'autre, et l'audit le montre ; rien ne l'empêche avant.
- (−) Si l'autorité de l'installation change, chaque agent doit recevoir la nouvelle, à la main.
- (−) La garde du centre (`TARGET_DENIED_CIDRS`) ne juge pas une adresse de site : c'est l'agent qui le fait. ADR-0222 recevra un additif.
- (−) Un opérateur qui atteint la cible par un autre chemin contourne le bastion : le pare-feu du site doit l'empêcher.
- (−) **Hors périmètre** : Windows ; une sortie du site par un proxy HTTP ; les redirections de port SSH vers un site ; les cibles déclarées dans Kubernetes (ADR-0242) ; UDP.
- (−) **Non mesuré** : un vrai lien distant avec des pertes ; la répartition derrière un vrai répartiteur ; un site de centaines de sessions. Les incréments (a) et (d) le feront.

**Alternatives envisagées**

- **Ne rien livrer, conseiller un VPN** : fonctionne déjà, et reste possible. Un VPN ouvre un réseau entier, là où l'agent n'ouvre que des adresses et des ports, et l'audit d'OpenBastion ne le voit pas.
- **gRPC multiplexé (ADR-0103)** : deux à trois fois plus lent à l'écho sous charge, et une session non lue bloque les autres sans contrôle de flux écrit à la main.
- **Un proxy complet dans chaque site** : pas de liaison à relayer, mais des secrets et des enregistrements en clair dans chaque site. C'est ce que l'agent évite.
- **Un tunnel SSH inversé (`ssh -R`)** : outil connu, mais une clé donne un compte sur le bastion, et la liste des destinations se règle du mauvais côté.
- **QUIC** : un flux perdu ne retarde pas les autres, mais UDP est souvent fermé en sortie, et c'est une dépendance de plus.
- **L'agent connecté directement à chaque proxy** : pas de nouveau service, mais quatre ports publics sur les composants qui tiennent les secrets.

**Décidé par le propriétaire** le 31 décembre 2026 : la recommandation est retenue pour les trois questions.

1. **Un nouveau service, et un binaire à installer chez les clients ?** Oui : aucun service existant ne devrait recevoir des connexions de l'extérieur à côté de secrets.
2. **Des clés enregistrées, ou une autorité avec des certificats de 24 h (ADR-0104) ?** Les clés. L'autorité limite à un jour l'usage d'une clé volée, mais la clé de cette autorité devient le secret le plus précieux du service, et un site coupé plus d'un jour doit être enrôlé de nouveau.
3. **Sans capacité signée par tunnel (ADR-0105) ?** Oui, sans. Elle ne protégerait que si un autre service la signait ; elle ajoute des clés à distribuer aux sites et une horloge à tenir. La liste locale borne déjà un Agent Control compromis, et les secrets ne passent pas par lui.

**Additif du 31 décembre 2026, incrément (a) livré** — *choix renversables et mesures*

- **Le tunnel d'un proxy est une requête HTTP/1.1 qui devient la connexion** (`Upgrade: openbastion-tunnel`), sous le mTLS interne : pas de port de plus, et la règle par route s'applique.
- **Les messages entre l'agent et Agent Control sont du JSON précédé de sa longueur**, 4 Kio au plus.
- Le refus du proxy est un message de plus pour l'opérateur, `site_unreachable`, dit après 10 secondes sans agent.
- **Le port public borne** les connexions pas encore reconnues : 256, dont 64 par adresse. L'ADR le demandait sans chiffre.
- Après un remplacement par un autre processus de même clé, l'ancien attend 5 minutes avant de revenir.
- **Mesuré** sur 14 processus réels, 4 cœurs, sans délai réseau : 200 tunnels demandés d'un coup, tous ouverts en 610 ms ; une session coupée 5 ms après la révocation ; sur quatre sessions réparties, les deux de l'instance restée debout ont survécu à la mort de l'autre.
- **Toujours non mesuré** : un vrai lien avec des pertes, un vrai répartiteur. Renvoyé à (d).

**Additif du 1ᵉʳ janvier 2027, incrément (b) livré** — *choix renversables et sort du Security Agent*

- RDP, VNC, les cinq familles de bases, Kubernetes, les rotations et les comptes par session passent par un agent. Un seul chemin de code le fait, `agentlink.Through` : sans site, la connexion directe ; avec un site, l'agent ou rien.
- **Les contrôleurs Kerberos d'un compte RDP sont joints par le même site**, jamais en direct.
- **Le Password Vault demande lui-même ses tunnels**, puisqu'il change les mots de passe et crée les comptes de base. Ces connexions n'ont pas de session : il doit dire pourquoi (`rotation`, `database_account`), et l'audit l'écrit sous le compte. Un proxy ne peut pas le faire.
- **Un service sans `AGENT_CONTROL_URL` refuse** au lieu d'essayer en direct : le proxy refuse la session, le Vault refuse la rotation dès la création du compte.
- Le secret d'un autre site est refusé en un seul endroit, commun à tous les proxies, et l'audit écrit `session.host_key_mismatch`. Un secret du Vault ne se tape pas dans l'écran d'une machine de même adresse dans un autre site.
- La limite de connexions par base compte chaque site à part.
- **Inchangé** : pas de redirection de port SSH vers un site, pas de site pour une cible déclarée dans Kubernetes.
- **Security Agent** : accepté par le propriétaire le 1ᵉʳ janvier 2027 (ADR-0102, ADR-0106 sous Linux, ADR-0107, ADR-0110). Le tableau ci-dessus le disait proposé. Rien n'en est codé, et il ne fait pas partie des incréments de cet ADR.

**Additif du 1ᵉʳ janvier 2027, incrément (c) livré** — *choix renversables*

- Les sites ont leur onglet dans **Infrastructure**. Le formulaire d'un compte propose le site, et prévient si les sites n'ont pas pu être lus : un compte sans site ne peut plus en recevoir un.
- **L'alerte part après deux minutes sans agent**, une fois par panne pour toutes les instances, et le retour aussi. Elle est écrite à l'audit d'abord, puis poussée par le canal existant (ADR-0045). Si l'audit ne répond pas, elle est réessayée.
- Deux événements nouveaux, `agent.site_down` et `agent.site_up`. `agent.site_unreachable` reste ce qu'il était : une connexion demandée que personne n'a pu ouvrir.
- **Le texte d'enrôlement s'affiche en base64, en lignes de 76 caractères** : un terminal macOS coupe une ligne collée à 1 024 caractères. L'agent lit aussi le JSON de l'API.

**Additif du 1ᵉʳ janvier 2027, incrément (d) livré** — *l'installation ; remplace « Linux d'abord » et « hors périmètre : Windows »*

- **Linux, Windows et macOS, en amd64 et arm64, à la demande du propriétaire du projet.** L'agent est un service du système, sous un compte à lui : systemd, le gestionnaire de services de Windows, launchd. Sous Windows, sa clé appartient aux administrateurs, et il refuse de démarrer si un autre compte peut l'ouvrir.
- **Une archive par système et un script d'installation**, pas de `.deb`, `.rpm`, `.msi` ni `.pkg`. Le même commit donne les mêmes octets, et la CI atteste les archives (ADR-0094). Écarté pour l'instant : quatre formats à construire et à éprouver pour trois fichiers à poser.
- **Ni signature Windows, ni notarisation Apple** : elles demandent un certificat et un compte payants au nom du propriétaire. Une limite, dite dans le guide.
- **Une seule image de conteneur** : celle d'OpenBastion contient aussi l'agent. Écarté : une seconde image, à analyser et à attester pour un binaire.
- **Une instance d'Agent Control qui s'arrête laisse finir ses tunnels**, pendant `PROXY_DRAIN_SECONDS`, comme un proxy. Sans cela, mettre à jour le chart coupait toutes les sessions des sites. L'agent, lui, n'a pas d'arrêt progressif.
- **Une adresse pour toutes les instances** dans le chart, et non une par instance comme pour les proxies : l'agent ouvre des connexions jusqu'à être sur chacune.
- **Éteint par défaut** : `remoteSites.enabled` dans le chart, un second fichier pour Docker Compose.
- **Le répartiteur est mesuré** : deux agents se retrouvent sur les deux instances derrière un répartiteur TCP devant trois nœuds k3s, et derrière le Traefik de k3s, qui passe le TLS sans l'ouvrir. Les durées de chaque panne sont dans [le guide](../deployment/kubernetes.md#11-sites-isolés).
- **Le lien lointain est mesuré**, par un lien simulé entre deux espaces réseau, 50 ms aller-retour, quatre sessions SSH de 120 échos chacune :

| Pertes, dans chaque sens | Écho médian | 95 % | 99 % | Ouverture médiane | Ouverture la plus longue |
|---|---|---|---|---|---|
| sans distance ni perte | 12 ms | 16 ms | 18 ms | 79 ms | 83 ms |
| 0 % | 63 ms | 66 ms | 68 ms | 566 ms | 576 ms |
| 1 % | 60 ms | 64 ms | 338 ms | 565 ms | 855 ms |
| 3 % | 61 ms | 316 ms | 438 ms | 565 ms | 1,1 s |

- **Une session SSH au repos survit à une coupure totale de 10, 25 et 50 secondes** du lien, et répond à son retour ; une nouvelle s'ouvre alors en 2,4 s au plus.
- **Toujours non mesuré** : un vrai lien entre deux lieux ; un répartiteur de fournisseur de nuage ; un site de centaines de sessions ouvertes.
