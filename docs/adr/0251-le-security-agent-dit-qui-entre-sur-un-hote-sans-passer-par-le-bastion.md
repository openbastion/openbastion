# ADR-0251 — Le Security Agent dit qui entre sur un hôte sans passer par le bastion, en lecture seule

**Statut** `Accepté` · 1ᵉʳ janvier 2027 · accepté par le propriétaire du projet le même jour (« Accepter ADR-0251 »), avec les trois choix recommandés en fin de document. Mise en œuvre : incréments (a) à (e) livrés, macOS compris, voir les additifs. La revue des menaces l'accompagne : [`../security/threat-model-security-agent.md`](../security/threat-model-security-agent.md).

**Contexte** — OpenBastion enregistre ce qui passe par ses proxys. Il ne voit pas une connexion directe à la cible, un `sudo`, un compte ajouté à la main. Or c'est par là qu'on contourne un bastion.

Le Security Agent est accepté depuis le 1ᵉʳ janvier 2027 (ADR-0102, ADR-0106 sous Linux, ADR-0107, ADR-0110), sans code. Ces textes demandent un ADR d'incréments : réception, stockage, durée de conservation, accès, données personnelles. Le voici. Il les confronte aussi à de vrais programmes, et en corrige deux points.

*Mesuré le 1ᵉʳ janvier 2027, sur de vrais systemd 255, OpenSSH 9.6 et sudo 1.9.15, par une sonde non livrée*

| Question | Résultat |
|---|---|
| Que lit un compte sans privilège, membre du groupe `systemd-journal` ? | Les connexions SSH, les `sudo`, les créations de comptes. Sans ce groupe, rien |
| Peut-on relier une connexion à une session ? | **Oui avec un certificat éphémère** (ADR-0226) : `sshd` écrit `ID sess_0123456789`, le numéro de la session |
| Un utilisateur ordinaire peut-il inventer une connexion ? | **Oui.** `logger -t sshd "Accepted password for root…"` est accepté ; journald n'y voit pas `sshd`. Son **propre** `sshd`, lancé sous son compte, écrit une ligne au bon programme et au bon format. Seul le compte de l'émetteur (`_UID`) la distingue, et l'émetteur ne peut pas le choisir |
| Le nom tapé peut-il tromper une lecture naïve ? | **Oui** : `Invalid user root from 10.0.0.1 port 22 ssh2 from 127.0.0.1 port 49770`. La vraie adresse est la dernière |
| Des secrets dans ces lignes ? | **Oui** : un mot de passe tapé à la place du nom (`Invalid user Hunter2…`) et les arguments de `sudo` (`--password=hunter2`) |
| Une panne se rattrape-t-elle ? | Oui, le journal se relit depuis un repère. **Si le repère a été effacé, `journalctl` continue plus loin et sort avec le code 0, sans rien dire** |
| Un utilisateur peut-il faire effacer le journal ? | Il y a écrit 200 000 lignes en 4,3 s, soit 128 Mio |
| Voit-on changer un fichier qu'on ne peut pas lire ? | Oui pour `/etc/sudoers` : sa date de changement d'état bouge, même si sa date de modification est remise en place. **Non** pour `/root/.ssh` et les dossiers personnels fermés |
| Place d'un événement dans PostgreSQL | 441 octets, index compris (un million de lignes) |
| Effacer les vieux événements | `DELETE` de 270 000 lignes : 295 ms, et **aucune place rendue**. Retirer la partition du jour, un million de lignes : 38 ms, tout est rendu |

**Décision**

*1. À quoi il sert*

1. **La première question est : « qui est entré sur ce serveur sans passer par OpenBastion ? »** Le reste vient après. Ce n'est ni un EDR, ni un collecteur de journaux.
2. **Il ne fait qu'observer.** Il n'exécute aucun ordre du centre, ne modifie rien et ne bloque rien. Arrêté, les contrôles du PAM restent entiers.

*2. Les pièces*

3. **`openbastion-security-agent`**, un second programme, avec son compte, son dossier et sa clé. Il ne partage rien avec `openbastion-agent` sauf des bibliothèques (ADR-0102).
4. **Host Telemetry**, un nouveau service, **éteint par défaut**. Un port public pour ces agents, une écoute interne sous mTLS, et sa propre base. Il ne joint ni le Vault, ni Agent Control.
5. **L'agent envoie** des lots JSON en HTTPS, TLS 1.3, sortant. Il n'ouvre aucun port. Aucune dépendance nouvelle ; les messages de `proto/agent/v1/telemetry.proto` ne sont pas repris.

*3. L'identité*

6. **Celle d'ADR-0250** : la clé naît sur l'hôte, le centre en garde l'empreinte, et un jeton de 256 bits, à usage unique, l'enrôle en 10 minutes. L'agent n'accepte que l'identité `host-telemetry` de son installation.
7. **Un hôte se déclare avec les adresses et le site des comptes qui le visent.** C'est le service qui écrit l'hôte sur chaque événement, d'après la clé. Un agent ne peut donc parler que de sa machine.
8. **Un agent par hôte.** Révoqué, il est refusé au lot suivant.

*4. Ce qui est collecté, et ce qui ne l'est jamais*

| Famille | Ce qui part | Ce qui ne part pas |
|---|---|---|
| Connexion SSH | résultat, méthode, compte **s'il existe sur l'hôte**, adresse et port, numéro de session du certificat, empreinte de la clé | le nom tapé quand le compte n'existe pas |
| `sudo` | compte, compte visé, chemin du programme, accepté ou refusé | **les arguments**, le dossier courant |
| Comptes et groupes | compte ou membre ajouté, retiré, changé d'UID | tout ce qui vient de `/etc/shadow` |
| Fichiers surveillés | chemin, propriétaire, droits, taille, dates ; une empreinte si l'agent peut lire le fichier | le contenu |
| Santé | perte, retard, redémarrage | |

9. **Jamais la ligne brute du journal.** L'agent en tire des champs connus. Une ligne d'un programme attendu qu'il ne comprend pas est **comptée** (`unparsed`), pas envoyée.
10. **Une ligne n'est crue que si son émetteur l'est**, d'après les champs que pose journald : `sshd` sous le compte 0 ; `sudo` par son programme. journald ne relève pas toujours le programme d'un processus déjà terminé : une ligne qui se dit de `sshd` ou de `sudo` sans que ce soit établi est comptée (`unverified`), jamais crue.
11. **Les échecs de connexion sont groupés** par minute, compte et adresse, avec un nombre. Une attaque par mots de passe ne remplit donc pas la base.
12. **La liste des fichiers est fixe, dans le programme** : configuration de `sshd`, `sudoers`, comptes, groupes. Le centre ne peut pas demander de lire un autre fichier.

*5. Rien ne se perd en silence*

13. **Pas de file locale : le journal du système en tient lieu.** L'agent garde seulement où il en est, après l'accusé du centre. C'est un changement au point 4 d'ADR-0107, qui demande une file chiffrée : elle copierait des données personnelles déjà présentes, sous une clé posée à côté.
14. **En reprenant, l'agent compare la première entrée à son repère.** Différente : il envoie `collection.lost`, avec la période. Le repère avance même quand rien ne se passe, pour ne pas crier à tort.
15. **Chaque événement porte un numéro qui se suit.** Le centre n'accepte que le suivant ; un lot renvoyé est acquitté sans doublon, un trou est refusé et signalé. Même numéro, autre contenu (une machine clonée) : `host.agent_conflict`.
16. **Un signe de vie par minute.** Après 5 minutes de silence : `host.agent_silent`, une fois, puis le retour.
17. **Bornes** : 500 événements et 256 Kio par lot, 1 Kio par événement. Un agent trop bavard reçoit `429` et attend : il prend du retard, il ne perd rien tant que le journal garde ses entrées.

*6. Relier à une session*

18. **Trois réponses, jamais plus que ce qu'on sait** :
    - **Session** : le certificat porte un numéro, et le Session Broker confirme que cette session existe, visait cet hôte et était ouverte.
    - **Par le bastion, session non identifiée** : pas de certificat, mais l'adresse est l'une de celles que l'administrateur a déclarées comme étant d'OpenBastion.
    - **Hors du bastion** : tout le reste, y compris un numéro que le Broker ne reconnaît pas.
19. **Une connexion réussie hors du bastion déclenche une alerte**, `host.login_outside_bastion`, par le canal existant (ADR-0045) : une par hôte toutes les 10 minutes au plus, avec le nombre.

*7. Séparé de la preuve*

20. **Les observations restent dans la base de Host Telemetry**, marquées `source: host-agent`. Elles n'entrent pas dans la chaîne d'audit.
21. **Host Telemetry n'écrit à l'audit que sous `host.*`** : gestes d'administration avant leur effet, et alertes, qui portent `said_by: agent`. L'Audit Service refuse tout autre nom venant de lui. Aucun agent ne peut donc fabriquer un `session.*`.

*8. Données personnelles*

22. **Conservées 30 jours**, réglable de 1 à 365 (`HOST_TELEMETRY_RETENTION_DAYS`), en partitions d'un jour, retirées entières. Hors bornes, le service ne démarre pas.
23. **Lire demande un droit nouveau**, `host:telemetry:read`, qu'aucun rôle ne reçoit d'office, et chaque lecture est auditée (comme ADR-0212). Aucun export.
24. **Retirer un hôte n'efface pas ses événements** avant leur terme : un administrateur ne doit pas pouvoir faire disparaître une trace par ce geste.

*9. Les privilèges, sous Linux*

25. **Un compte sans capacité, membre de `systemd-journal`.** `journalctl` est lancé par son chemin complet, avec des arguments fixes ; rien d'autre n'est exécuté. L'unité systemd retire le reste (ADR-0106).
26. **Un assistant privilégié, séparé et éteint par défaut, pour les clés SSH autorisées.** Ajouter une ligne à `authorized_keys` est le moyen le plus simple de contourner un bastion, et l'agent ne peut pas la voir. L'assistant a la capacité de lire tous les fichiers (`CAP_DAC_READ_SEARCH`), pas de réseau, et ne rend que l'empreinte des clés de chaque compte.

**Mise en œuvre**, chaque incrément livré par une PR, avec la revue des menaces reprise sur son code :

- **(a)** Host Telemetry, l'agent, enrôlement et révocation, connexions SSH et `sudo`, pertes et silence, conservation, lecture par l'API. Linux.
- **(b)** Le lien avec les sessions, l'alerte hors du bastion, les écrans.
- **(c)** Comptes, groupes, fichiers surveillés ; l'assistant des clés autorisées.
- **(d)** Chart, Docker Compose, paquet Linux, pannes sur k3s, et volume réel mesuré.
- **(e)** Windows.

**Reporté, à décider par un autre ADR** : processus lancés, services, connexions réseau. ADR-0107 les met dans les premières familles. Les processus demandent des droits de plus (auditd ou eBPF), un volume sans commune mesure, et leurs arguments portent des secrets. Aucun ne répond à la première question.

**Conséquences**

- (+) Une connexion qui évite le bastion se voit, sur un hôte équipé.
- (+) Avec un certificat éphémère, une connexion se rattache à sa session sans hypothèse sur les adresses.
- (+) **Agent compromis** : il ment sur sa propre machine, et sur elle seule. Il ne reçoit ni secret, ni ordre.
- (−) **Qui est root sur l'hôte peut mentir ou se taire.** L'arrêt se voit au bout de 5 minutes ; le mensonge, non. Une absence d'alerte ne prouve rien.
- (−) **Le groupe `systemd-journal` lit tout le journal de l'hôte**, y compris ce que d'autres programmes y écrivent par erreur. C'est le prix pour ne pas être root.
- (−) **Un compte à mot de passe ou à clé stockée n'est rattaché que par l'adresse.** Derrière une traduction d'adresses partagée, une connexion directe peut passer pour une connexion par le bastion.
- (−) Un utilisateur local qui remplit le journal plus vite qu'il n'est lu fait perdre des entrées. La perte est signalée, son contenu est perdu.
- (−) Le mot `sudo` ne couvre ni `su`, ni `doas`, ni un programme setuid.
- (−) Un service, une base et un port public de plus.
- (−) Un nombre d'hôtes et d'événements qu'on ne connaît pas : avec une hypothèse de 500 hôtes et 2 000 événements par jour, 30 jours tiennent en 13 Go.
- (−) Informer les personnes observées, et consulter qui doit l'être, revient à celui qui installe.
- (−) **Hors périmètre** : systèmes sans systemd, macOS, conteneurs, mise à jour automatique, réponse automatique, envoi vers un SIEM.
- (−) **Non mesuré** : la limite de journald (10 000 lignes en 30 s par service, d'après sa configuration), les autres distributions et versions d'OpenSSH, dont celles où le programme s'appelle `sshd-session`, et le débit de réception. À faire en (a) et (d).

**Alternatives envisagées**

- **Recevoir dans Agent Control**, qui a déjà un port public : un service de moins. Mais le programme qui lit ce que disent des centaines d'hôtes tiendrait aussi les tunnels de toutes les sessions des sites. ADR-0102 sépare les deux pour cette raison.
- **Recevoir dans l'Audit Service** : rejeté par ADR-0110. Il serait aussi exposé au public, lui dont l'arrêt refuse les sessions.
- **Conseiller un agent du marché** (Wazuh, Elastic Agent, `syslog`) : plus complet, et reste possible à côté. Il ne connaît pas les sessions d'OpenBastion, et ne répond donc pas seul à la première question.
- **Lire `/var/log/auth.log`** : présent sans systemd, mais n'importe qui y écrit par `logger`, et l'émetteur n'y est pas.
- **Lire les fichiers du journal sans `journalctl`** : aucun programme à lancer, mais un format binaire compressé à relire soi-même, dont la bibliothèque standard de Go n'a pas les algorithmes.
- **Envoyer les lignes brutes et trier au centre** : plus souple, mais des mots de passe partiraient (mesuré).
- **Une clé d'agent partagée avec `openbastion-agent`** : interdit par ADR-0102.

**Décidé par le propriétaire** le 1ᵉʳ janvier 2027 : la recommandation est retenue pour les trois questions.

1. **Un nouveau service, Host Telemetry ?** Oui. Un service, une base et un port public de plus, mais ce que disent les hôtes n'approche ni les tunnels, ni l'audit.
2. **Le journal du système à la place d'une file chiffrée (point 13) ?** Oui. Cela change un point d'ADR-0107, qui reçoit un additif. La contrepartie : ce que le système efface avant l'envoi est perdu, et signalé.
3. **Linux d'abord, puis Windows en (e) ?** Oui. Les cibles RDP sont des Windows, donc il en faut un. Avant (e), il reste à accepter la partie Windows d'ADR-0106, encore proposée, et à faire un essai de ce qu'un compte sans privilège lit dans le journal de sécurité de Windows. Écarté : livrer les deux systèmes dès (a), plus lent à voir.

**Additif du 1ᵉʳ janvier 2027 — incrément (a) livré**

*Ce que le code a changé au texte*

- **Point 10, précisé.** `sudo` se termine aussitôt qu'il a refusé une commande : journald n'a alors plus son chemin (`_EXE`), 30 fois sur 30. Tous les refus auraient été comptés sans être crus. L'agent accepte donc aussi le nom du programme (`_COMM`) **avec** des capacités (`_CAP_EFFECTIVE`), ce qu'un programme ordinaire n'a pas. Le nom écrit dans la ligne doit toujours être celui du compte qui a lancé `sudo` : là où un utilisateur peut créer un espace de noms, il peut donc mentir, mais sur lui seul. Sous une forte charge, même cela a manqué 2 fois sur 60, et jamais au repos : ces lignes sont comptées `unverified`.
- **Point 17, corrigé** : 2 Kio par événement, et non 1. L'événement le plus long que les bornes de ses champs permettent, encodé en JSON, dépasse 1 Kio.
- **Point 18** : d'ici (b), le numéro lu dans un certificat s'appelle `claimedSession`, et rien ne dit qu'il est vrai.
- **Point 21** : quatre alertes existent : `host.agent_silent`, `host.agent_back`, `host.agent_conflict` et `host.collection_lost`. Les deux dernières une fois par heure au plus. Audit Service arrêté, elles attendent en base.
- Une base de Host Telemetry remise à un état antérieur est distinguée d'un clone : l'agent dit `centre_went_back`, et reprend.

*Mesuré, sur de vrais systemd 255, OpenSSH 9.6 et sudo 1.9.15*

| Question laissée ouverte | Résultat |
|---|---|
| Que fait journald d'un flot d'échecs ? | Il l'écarte lui-même et le dit. 30 001 échecs, sous une limite ramenée à 1 000 lignes par 5 s : 3 251 gardés, en 4 événements ; 26 750 annoncés perdus. Aucun n'a disparu sans être dit. Sa limite par défaut grandit avec la place libre du disque |
| Un agent tué sans prévenir (`kill -9`) | Ni perte, ni doublon |
| Un journal effacé pendant que l'agent est arrêté | `collection.lost`, avec la période |

Les attaques T1, T2, T3, I1 et I2 sont rejouées par cet essai, à chaque changement, sur Ubuntu 22.04 et 24.04, `amd64` et `arm64` (`.github/workflows/agent.yml`).

**Reste non mesuré** : Debian, Red Hat et leurs dérivés ; OpenSSH 9.8 et suivants ; le débit de réception et le volume réel, en (d).

**Additif du 1ᵉʳ janvier 2027 — incrément (b) livré**

- **Défaut de (a), corrigé.** L'agent attendait un numéro de la forme `sess_…`, celle de la sonde. Un vrai numéro est `session_` suivi de 16 chiffres hexadécimaux. Il n'aurait donc reconnu aucun certificat d'OpenBastion. Trouvé en reliant une vraie session, sur processus réels.
- **Point 18, précisé.** Le Session Broker compare le site, l'adresse, **le compte** et l'heure, à 2 minutes près pour l'écart des horloges. Un numéro qu'il ne reconnaît pas reste hors du bastion, même venu d'une adresse d'OpenBastion. Un quatrième état existe, **en attente** : le Broker n'a pas encore répondu. Il se voit, et se règle seul.
- **Les adresses d'OpenBastion se donnent par site** (`HOST_TELEMETRY_BASTION_ADDRESSES`) : une même adresse privée est une autre machine dans un autre site. Un réseau plus large que `/8` est refusé.
- **Point 19** : la première connexion alerte aussitôt ; les suivantes sont comptées, et dites 10 minutes plus tard en une fois.
- **Un appel de plus entre services** : Host Telemetry vers le Session Broker, une seule route, en lecture. L'inverse n'existe pas : Host Telemetry arrêté, les sessions continuent.
- **Écrans** : « Hôtes surveillés » et « Activité des hôtes ». Le second ne se relit pas seul, parce que chaque lecture est auditée.

**Additif du 1ᵉʳ janvier 2027 — incrément (c) livré**

- **Dit en plus** : comptes locaux, groupes, fichiers qui décident des accès, et clés SSH autorisées. L'agent regarde toutes les 10 secondes ; ce qui était là au premier regard n'est pas dit.
- **Un changement est dit une fois**, même si l'agent est tué au milieu d'un envoi : il garde ce qu'il a vu, et le numéro que tient le centre dit s'il l'a reçu. Un changement fait pendant son arrêt est dit à son retour.
- **Point 26, précisé.** L'assistant a son propre compte, et rend un fichier d'empreintes lisible du seul groupe de l'agent, chaque minute, au lieu d'un tube. Ils ne se parlent donc pas. systemd met `/etc/shadow` et la clé de l'agent hors de sa portée.
- **Une attaque de plus, T9** : un utilisateur pouvait cacher une clé en rendant un autre de ses fichiers illisible. Ce qui se lit est toujours dit, et le compte est nommé.
- **Ces changements n'alertent pas.** Choix renversable : une mise à jour du système en produit, et une alerte que l'on apprend à ignorer ne sert plus.
- **Limites trouvées** : là où `/etc/sudoers.d` est fermé aux autres comptes (il est ouvert sur Ubuntu 24.04), une règle modifiée sur place n'y est pas vue ; `AuthorizedKeysCommand` et le contenu de `TrustedUserCAKeys` ne sont pas suivis.

**Additif du 1ᵉʳ janvier 2027 — incrément (d) livré**

- **Installer Host Telemetry** : `monitoredHosts.enabled` dans le chart, ou un second fichier Docker Compose, qui s'ajoute à une installation existante. Éteint par défaut dans les deux cas. Le chart refuse de s'installer sans l'adresse donnée aux agents, ni les adresses autorisées à joindre ce port ; il rappelle celles d'OpenBastion si elles manquent.
- **Installer l'agent** : une archive par architecture, `amd64` et `arm64`, avec les empreintes de toutes les archives dans un seul `SHA256SUMS`. L'essai sur vraie machine installe désormais ces archives.
- **Pannes, sur un k3s à trois nœuds et vingt hôtes** : une instance tuée, plus aucune instance, une mise à jour, PostgreSQL tué, un nœud perdu. 4 931 connexions envoyées, chacune présente une fois. Les sessions s'ouvrent pendant l'absence de Host Telemetry. L'agent y est rejoué par son protocole, avec ses délais ; le vrai programme est éprouvé par `TestRealHost`.
- **Débit mesuré** : 99 000 événements par seconde en paquets pleins, 2 300 un par un, sur une machine à 4 cœurs qui porte aussi la base. **Volume** : environ 400 octets par événement.
- **Reste non mesuré** : le volume d'un vrai parc, Debian, Red Hat et leurs dérivés, OpenSSH 9.8 et suivants.

**Additif du 1ᵉʳ janvier 2027 — incrément (e) livré : Windows, et macOS**

Le propriétaire a demandé les deux le même jour : « Commencer l'incrément b et les autres incréments, en plus pour MacOS. » macOS n'est donc plus hors périmètre, et la partie Windows d'[ADR-0106](0106-les-agents-sont-isoles-et-fonctionnent-avec-des-privileges-minimaux.md) est acceptée.

*Essayé d'abord, sur les machines de GitHub : Windows Server 2022 et 2025, Windows 11 (arm64), macOS 15 (arm64 et Intel)*

| Question | Résultat |
|---|---|
| Que lit un compte de service sans privilège, sous Windows ? | Rien du journal de sécurité. Membre de « Lecteurs des journaux d'événements », tout, sans autre droit |
| Qui peut écrire dans ces journaux ? | Celui de sécurité : Windows seul. **Celui d'OpenSSH : n'importe quel utilisateur**, mais chaque entrée porte le compte qui l'a écrite, et il ne peut pas le choisir |
| Un journal effacé se voit-il ? | Oui : les numéros continuent, et l'effacement est lui-même la première entrée |
| Windows inscrit-il les connexions sans réglage ? | Oui sur ces trois systèmes, réussites et échecs. Un administrateur peut l'arrêter, et cet arrêt est inscrit |
| Que lit un compte sans privilège, sous macOS ? | **Rien** : `log` exige un vrai administrateur. Le groupe `admin` seul ne suffit pas |
| macOS garde-t-il les lignes de `sshd` ? | En mémoire seulement. Ce qui précède un arrêt peut être perdu |
| `sudo`, sous macOS | N'inscrit que ce qu'il **refuse**, sauf réglage (`Defaults log_allowed`) |

*Windows*

- **Un compte de service sans mot de passe** (`NT SERVICE\openbastion-security-agent`), membre de « Lecteurs des journaux d'événements », avec le seul privilège que tout compte possède. Rien n'est exécuté : les journaux sont lus par l'interface de Windows.
- **Ce qui part** : les bureaux à distance (`remote.login`, méthode `rdp`) ; les entrées par le réseau d'un **administrateur** (`network` : partages, WinRM…), comptées par minute ; les refus, groupés comme ceux de SSH ; les comptes créés, renommés, activés, désactivés, supprimés, dont le mot de passe est réinitialisé ; les groupes ; les connexions SSH ; la configuration d'OpenSSH et les clés des administrateurs.
- **L'entrée par le réseau d'un compte ordinaire n'est pas dite** : c'est ce que fait tout poste qui ouvre un partage. Choix renversable.
- **Une ligne d'OpenSSH n'est crue que si le système l'a écrite** (point 10).
- **Qui fait cesser l'inscription des connexions est vu** : `watch.stopped`, famille `logins`. L'installation avertit si la politique d'audit les laisse de côté. Elle ne la change pas : cette politique appartient à l'hôte, ou à son domaine.

*macOS*

- **Un assistant sous root, séparé**, lance `/usr/bin/log` avec des arguments fixes et en passe la sortie, **sans la lire**, à un programme qui tourne sous le compte de l'agent. Celui-là garde les lignes de `sshd` et de `sudo`. Aucun texte du journal n'est donc lu par root. C'est le « helper étroit » du point 3 d'ADR-0106, et il est **nécessaire** : sans lui, l'agent ne voit rien. Écarté : enfermer l'assistant dans `sandbox-exec`, où `log` refuse de démarrer.
- **Un arrêt de cet assistant de plus d'une minute est dit** (`collection.lost`, `reader_stopped`).
- `--log-sudo` fait inscrire à macOS les `sudo` acceptés. Éteint par défaut, parce que cela change la configuration de l'hôte.
- L'assistant des clés autorisées est celui du point 26, éteint par défaut aussi.
- Une connexion par le partage d'écran n'est pas lue.

*Commun*

- Les événements `remote.*`, `account.enabled`, `account.disabled`, `account.password_reset` et `account.renamed` s'ajoutent au contrat. Host Telemetry se met à jour avant les agents.
- **Le lien avec les sessions ne change pas** : une session RDP ne porte pas de numéro, elle se reconnaît donc par l'adresse.
- L'essai sur vraie machine (`TestRealWindows`, `TestRealMac`) installe les archives livrées, à chaque changement, sur ces cinq systèmes.
