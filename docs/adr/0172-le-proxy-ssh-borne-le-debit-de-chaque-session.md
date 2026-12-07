# ADR-0172 — Le proxy SSH borne le débit de chaque session, dans chaque sens, si l'installation le demande

**Statut** `Accepté` · 7 décembre 2026, sur le go du propriétaire du projet (« ADR-0172, accepté », le 7 décembre 2026)

**Contexte**

- **ADR-0082 § 6** demande que le flux rsync soit relayé « avec limites de débit/temps et annulation immédiate sur révocation, expiration ou erreur fatale ».
  - Le temps est borné par l'expiration de la session (ADR-0018). Sur OpenSSH réel, un rsync s'arrête 4 à 14 ms après la révocation (#415).
  - La mémoire est bornée : 2 Gio dans chaque sens font croître la mémoire du proxy de 6 Mio, comme 256 Mio (#416).
  - **Le débit, lui, n'est borné par rien.** Le seul frein est `--bwlimit`, que choisit le client, c'est-à-dire l'opérateur.
- **Mesuré** (#416, machine de développement) : un seul rsync à travers le proxy pousse 57 Mo/s.
  - Une poignée de sessions de transfert peuvent saturer le lien du proxy, celui de la cible, ou le disque de la cible.
  - Une session interactive voisine, ou un administrateur qui doit couper une session, subit alors cette saturation.
- **Ce qui existe déjà** :
  - le nombre de tickets par utilisateur (Gateway, ADR-0016) ;
  - la taille d'un paquet SFTP (1 Mio, ADR-0038) ;
  - la durée d'une session.
  - Le débit ne fait partie d'aucun de ces réglages.
- **Ce que le proxy voit** : les octets de la session, après le déchiffrement côté client et avant le chiffrement vers la cible, dans les deux sens et quel que soit le mode (shell, SFTP, scp, rsync). C'est le seul endroit commun à tous les modes.

**Décision**

1. **Une limite de débit par session et par sens**, appliquée par le proxy SSH aux octets de la session :
   - client vers cible, et cible vers client, chacun avec sa propre limite ;
   - pour tous les modes (shell, SFTP, scp, rsync). Un shell n'en souffre pas : il est loin de toute limite raisonnable, et un `cat` d'un gros fichier n'est qu'un transfert sous un autre nom.
2. **Réglage par l'installation** : `SSH_SESSION_MAX_BYTES_PER_SECOND`, en octets par seconde.
   - Absente ou `0` : aucune limite, le comportement d'aujourd'hui (renversable : une installation qui la veut la pose).
   - Toute autre valeur doit être un entier de 64 Kio/s à 10 Gio/s. Sinon, **le proxy refuse de démarrer** : une limite mal écrite ne doit pas devenir silencieusement « aucune limite ».
   - Le proxy dit au démarrage la limite qu'il applique.
3. **Algorithme** : un seau à jetons par sens, rempli au débit réglé, d'une capacité d'une seconde de débit.
   - Une écriture qui dépasse attend ses jetons ; elle n'est ni tronquée ni refusée.
   - L'attente s'interrompt dès que la session est coupée (révocation, expiration) : borner le débit ne retarde jamais une coupure.
   - Écrit dans le dépôt, sans dépendance nouvelle (`golang.org/x/time/rate` n'est pas dans le `go.work`).
4. **Ce que l'enregistrement en dit** : la ligne de début d'un transfert rsync, SFTP ou scp ne change pas. La limite appliquée est écrite une fois par session, à son ouverture (`session rate limit: <n> bytes/s each way`), pour que l'auditeur sache pourquoi un transfert a duré. Aucun événement par attente : ce serait remplir l'enregistrement de bruit.
5. **Hors de cette décision** :
   - une limite **par compte** (une cible fragile, une autre non), qui demanderait un champ au Vault et à son contrat ;
   - un **quota** d'octets par session, qui couperait au lieu de ralentir ;
   - une limite **globale** du proxy, toutes sessions confondues.
   - Chacun serait son propre ADR. La limite par session couvre le cas mesuré : une session qui sature tout.

**Conséquences**

- (+) Une installation borne ce qu'une session peut consommer, quel que soit ce que choisit l'opérateur.
- (+) Un seul mécanisme pour tous les modes, au seul endroit qui les voit tous.
- (+) Par défaut, rien ne change. Une valeur invalide arrête le proxy au lieu d'être ignorée.
- (−) **Plusieurs sessions** d'un même utilisateur additionnent leurs débits. Le budget de tickets de la Gateway en borne le nombre, pas la somme.
- (−) La limite est la même pour toutes les cibles d'une instance du proxy. Une cible plus fragile qu'une autre demande la limite par compte, hors de cette décision.
- (−) La limite porte sur les octets de la session, pas sur ceux du réseau : le chiffrement SSH et la compression de rsync (`-z`) font que le lien voit un peu plus, ou beaucoup moins.
- (−) Une attente par écriture coûte une horloge ; à mesurer sur le shell interactif, qui doit rester sans délai perceptible sous la limite.

**Alternatives envisagées**

- **S'en remettre à `--bwlimit` du client** : écarté. C'est le client qui choisit, et rien n'oblige un opérateur à le donner. Le proxy contrôle ce qui passe, c'est sa raison d'être.
- **Limiter au niveau du système** (`tc`, quotas réseau de l'hôte ou du conteneur) : écarté comme seule réponse. Cela borne la machine, pas une session, et ne sait rien de qui transfère. Une installation peut l'ajouter en plus.
- **Limiter la connexion chiffrée vers la cible** (`net.Conn`) plutôt que les octets de la session : écarté. Elle ne mesure qu'un sens utile à la fois, et la compression la rend sans rapport avec ce que l'opérateur transfère.
- **Une limite par compte dès maintenant** : différé. Elle demande un champ au Vault, une route d'administration, l'Admin UI et un passage par le contrat de `fetch-credential`. Rien n'indique encore qu'une installation en a besoin.
- **Un quota d'octets qui coupe la session** : écarté pour ce problème. Couper n'est pas ralentir ; un quota répond à une autre question (l'exfiltration), qui mérite sa propre analyse.

**Mise en œuvre — incréments 2 et 3, 7 décembre 2026**

- `sshcodec/ratelimit.go` :
  - `ParseSessionRate` lit `SSH_SESSION_MAX_BYTES_PER_SECOND` (bornes 64 Kio/s à 10 Gio/s ; toute autre valeur arrête le proxy) ;
  - un seau à jetons par sens, d'une capacité d'une seconde. Une écriture est découpée en morceaux d'au plus cette capacité ; une lecture prend ses jetons après coup ;
  - l'attente s'arrête sur l'annulation du contexte de la session ;
  - `limitClient` garde les méthodes du canal SSH (statut de sortie, erreur standard), dont le codec a besoin.
- `codec.go` : la limite, quand elle est posée, est enregistrée (`session rate limit: <n> bytes/s each way`) avant tout relais, pour tous les modes. Si elle n'est pas acquittée, rien ne démarre. Le proxy dit au démarrage la limite qu'il applique.
- **Preuves** :
  - unitaires : bornes de la configuration, seau sur une horloge factice (une seconde d'avance, puis le débit ; une capacité qui ne dépasse pas une seconde), coupure qui interrompt l'attente en moins de 100 ms, débit tenu dans les deux sens en temps réel ;
  - au niveau du codec : la limite d'abord dans l'enregistrement, puis le transfert. Une limite non acquittée ne démarre rien. Sans limite, rien n'est écrit ;
  - mutations : 8 sur 9 tuées. Le survivant ajoute une valeur, `"x"`, aux valeurs « sans limite » ; il est dégénéré, puisque le test vérifie des valeurs refusées et que `"x"` n'en fait pas partie ;
  - sur OpenSSH réel (`TestRsyncInterop_TheProxyBoundsEachSessionsRate`, Debian, limite de 2 Mio/s) :
    - 16 Mio envoyés en 7,29 s et récupérés en 7,27 s, pour un minimum de 7 s, SHA-256 juste ;
    - une révocation sous limite coupe en 6 à 7 ms ;
    - un shell interactif répond en 166 ms ;
  - contre-épreuve : sans le branchement du limiteur, 16 Mio passent en 1,07 s et 0,31 s, et le test échoue.
- **Constaté en chemin, hors de cette décision** : en mode shell, le proxy ne transmet pas au client le statut de sortie de la cible. `ssh` finit en 255, avec ou sans limite. C'est noté au backlog. **Corrigé le 7 décembre 2026** : le proxy rend au client le statut que la cible donne en fin de shell, comme sshd.

**Mise en œuvre prévue**

1. Incrément 1 : cet ADR.
2. Incrément 2 :
   - le seau à jetons et son lecteur de configuration, avec des tests unitaires (débit tenu, capacité d'une seconde, coupure qui interrompt l'attente, valeurs refusées au démarrage) ;
   - son branchement dans le codec SSH, pour tous les modes ;
   - la ligne d'enregistrement à l'ouverture ;
   - la documentation d'administration et les limites connues.
3. Incrément 3 : sur OpenSSH réel (`make test-rsync-interop`), un rsync de 16 Mio sous une limite de 2 Mio/s dure au moins 7 s, et sans limite bien moins. Une révocation sous limite coupe toujours en quelques millisecondes. Un shell interactif sous limite répond sans délai mesurable.

**Références**

- [ADR-0082 — rsync à travers le proxy SSH](0082-rsync-distant-passe-par-le-proxy-ssh-sans-shell-arbitraire.md)
- [ADR-0038 — SFTP et SCP à travers le proxy](0038-sftp-et-scp-a-travers-le-proxy-chaque-transfert-est.md)
- [ADR-0018 — Terminaison effective d'une session](0018-rendre-la-terminaison-reelle-cote-proxy-le-broker-fait.md)
- [ADR-0016 — Budgets de la Gateway par utilisateur](0016-un-budget-par-identite-sur-les-actions-de-session-qui.md)
