# ADR-0222 — Toute connexion vers une cible passe par une garde d'adresse commune, appliquée après la résolution

**Statut** `Accepté` · 22 décembre 2026, par le propriétaire. Mis en œuvre le même jour (voir la fin de page). Annoncé sous le numéro provisoire 0221 dans `docs/analysis/`, pris depuis par la restauration vidéo.

**Contexte** — GAP-013 (`docs/security/known-limitations.md`). L'adresse d'une cible vient du Vault et son identité est épinglée (ADR-0039, ADR-0048) : le secret ne part donc pas vers un inconnu. Mais la socket, elle, s'ouvre sans contrôle. Un compte dont l'hôte est ou se résout en `127.0.0.1`, `169.254.169.254` ou un service interne fait du proxy un point de sondage.

Relevé dans le code le 22 décembre 2026 :

| Chemin | Où | Garde | Délai de connexion |
|---|---|---|---|
| Shell, SFTP et SCP par client SSH | `ssh_server.go:148` (`net.Dial`) | aucune | **aucun**, ni contexte |
| Terminal web | `ssh_terminal.go:180` | aucune | 10 s |
| SFTP du navigateur | `ssh_sftp.go:150` | aucune | 10 s |
| RDP | `pkg/rdp/transport.go:99` | aucune | réglable |
| KDC Kerberos d'un compte RDP | `pkg/rdp/kerberos.go`, par `go-krb5` (ADR-0100) | aucune | réglable |
| VNC | `pkg/vnc/client.go:128` | aucune | réglable |
| **Rotation et vérification d'un mot de passe** | Password Vault, `ssh_target.go:36` (ADR-0037) | aucune | 15 s |
| Tunnels SSH | `ssh_tunnel.go`, `safeSSHTunnelIP` (ADR-0204) | oui | réglable |

Deux points n'étaient pas dans GAP-013 : le **Password Vault** compose lui aussi vers la cible, depuis le service qui détient les secrets, et les **KDC** sont des adresses fournies par le compte.

La garde des tunnels ne peut pas être généralisée telle quelle. Exécutée sur des adresses pièges, `safeSSHTunnelIP` refuse bien `169.254.169.254`, `::ffff:169.254.169.254` et `100.64.0.1`, mais **accepte** des adresses IPv6 qui contiennent une IPv4 interdite : `64:ff9b::a9fe:a9fe` et `64:ff9b:1::a9fe:a9fe` (NAT64), `2002:a9fe:a9fe::` (6to4), `::127.0.0.1` (forme obsolète). L'effet suppose un réseau qui traduit ces préfixes, et, pour un tunnel, une destination que l'administrateur a autorisée.

**Décision**

1. **Un module `pkg/targetdial`**, sans autre dépendance que la bibliothèque standard, porte la table des adresses refusées et le seul `Dialer` autorisé vers une cible. Il n'est pas dans `pkg/proxycore`, contrairement à la première proposition : `pkg/rdp`, `pkg/vnc` et le Password Vault n'en dépendent pas et n'ont pas à le faire.
2. **Le contrôle se fait dans `net.Dialer.Control`**, donc après la résolution DNS, sur l'adresse exacte qui va être composée, et pour chaque adresse tentée. Un nom qui change de réponse entre deux résolutions ne le contourne pas. La première adresse refusée fait échouer toute la connexion : on n'essaie pas la suivante.
3. **Toujours refusé, sans exception possible** : adresse non spécifiée, multicast, diffusion, `0.0.0.0/8`, `240.0.0.0/4`, et les métadonnées cloud (`169.254.169.254`, `168.63.129.16`, `100.100.100.200`, `fd00:ec2::254`).
4. **Refusé par défaut, avec exception déclarable** : boucle locale, lien local, `100.64.0.0/10`, plages de documentation et de test déjà refusées par ADR-0204.
5. **Permis par défaut** : les adresses privées (RFC 1918, `fc00::/7`), puisque les cibles d'un PAM y vivent.
6. **Une IPv6 qui contient une IPv4 est jugée sur les deux.** Pour les formes mappée, compatible, NAT64 (`64:ff9b::/96`, `64:ff9b:1::/48`) et 6to4 (`2002::/16`), l'IPv4 extraite passe la même table. Un préfixe NAT64 propre à l'exploitant n'est pas reconnaissable : il se déclare au point 7.
7. **Deux variables**, lues au démarrage par `ssh-proxy`, `rdp-vnc-proxy` et `password-vault` :
   - `TARGET_ALLOWED_CIDRS` : exceptions au point 4, jamais au point 3 ;
   - `TARGET_DENIED_CIDRS` : plages de l'exploitant à refuser en plus, d'abord celles de la plateforme (services OpenBastion, PostgreSQL, API Kubernetes). Elle l'emporte sur l'autre.

   Chacune : 32 préfixes au plus. Un préfixe illisible, avec des bits d'hôte, ou une exception qui recouvre le point 3 arrête le démarrage. Les valeurs effectives sont écrites au journal de démarrage et à l'audit (`proxy.target_policy_loaded`, `vault.target_policy_loaded`).
8. **Un refus** écrit `session.target_refused` (proxys) ou `vault.target_refused` (Vault), en échec, avec le compte, l'adresse résolue et la catégorie. L'opérateur ne reçoit qu'un code stable (ADR-0042), sans l'adresse résolue. Si l'audit est indisponible, le refus reste un refus.
9. **Le message brut du shell disparaît.** `ssh_server.go` renvoie aujourd'hui à l'opérateur le texte de l'erreur réseau, qui distingue un port fermé d'un délai dépassé. Il rend le même code qu'une cible injoignable, et la cause va au journal. La connexion y gagne un délai et le contexte de la session.
10. **`pkg/rdp` et `pkg/vnc` reçoivent la fonction de connexion dans leur configuration**, sans valeur par défaut : absente, `ErrInvalidTarget`. Le client Kerberos reçoit le même `Dialer` par `client.UseDialer` de `go-krb5`.
11. **Les tunnels gardent ADR-0204** (validation de toutes les réponses DNS, connexion à une IP validée) et remplacent leur table privée par celle de `pkg/targetdial`, ce qui ferme les formes du point 6.
12. **Un test de structure** analyse la syntaxe Go de `services/proxy`, `pkg/rdp`, `pkg/vnc` et du Password Vault, et refuse `net.Dial*`, `net.Dialer`, `tls.Dial*` et `ssh.Dial` hors de `pkg/targetdial`. Tout nouveau proxy, PostgreSQL compris, y est soumis.

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Table d'adresses : chaque ligne des points 3 à 6, plus les formes `::ffff:`, NAT64 et 6to4 de chaque IPv4 refusée.
- Sur chacun des chemins du tableau : un hôte littéral, puis un nom qui se résout en adresse interdite, puis un résolveur qui change de réponse. Attendu : aucune connexion reçue par un écouteur témoin, et un événement de refus.
- Rouge d'abord : les mêmes tests sur le code actuel ouvrent la connexion. Mutations : retirer `Control`, retirer le dépliage IPv6, inverser la priorité des deux variables.
- Un `net.Dial` ajouté à un proxy fait échouer le test de structure.

**Conséquences**

- (+) Un seul point de contrôle pour les huit chemins, Vault et KDC compris ; les mesures sont en fin de page.
- (−) **Rupture possible à la mise à jour** : une cible jointe par la boucle locale, le lien local ou `100.64.0.0/10` (c'est la plage de Tailscale et de certains opérateurs) est refusée tant qu'une exception n'est pas déclarée. À annoncer dans les notes de version. Les tests d'intégration dont la cible écoute sur `127.0.0.1` devront déclarer l'exception.
- (−) Les services internes ont des adresses privées : sans `TARGET_DENIED_CIDRS`, ils restent joignables. La garde ne devine pas la topologie, et ne remplace pas la limitation de la sortie réseau (pare-feu, NetworkPolicy).
- (−) Une exception vaut pour toute l'installation, pas pour un compte.
- (−) Un compte déjà enregistré avec une adresse refusée ne se découvre qu'à la connexion ou à la rotation.
- (−) L'adresse résolue entre dans l'audit : une information de topologie, lisible par ceux qui lisent le journal.

**Alternatives envisagées**

- **Valider l'hôte à l'enregistrement du compte** : contournable par le DNS ; utile au plus comme confort.
- **Résoudre, valider, puis composer l'IP** (ADR-0204) : sûr aussi, mais chaque appelant doit le refaire ; `Control` ne peut pas être oublié par celui qui utilise le `Dialer`.
- **Refuser toutes les adresses privées** : rend le produit inutilisable là où il sert.
- **Un processus tiers qui ouvre seul la socket** (Vauban) : une pièce de plus, pour un contrôle fait au même moment.
- **Seulement une règle réseau** : reste recommandée, mais n'existe pas partout et n'écrit rien à l'audit.

**Décidé par le propriétaire le 22 décembre 2026**

| Question | Réponse |
|---|---|
| `100.64.0.0/10` refusé par défaut ? | oui, comme les tunnels depuis ADR-0204 ; exception par `TARGET_ALLOWED_CIDRS` |
| Couvrir le Password Vault dans le même incrément ? | oui : c'est le service qui a le plus à perdre |

**Mis en œuvre le 22 décembre 2026**

Le code suit la décision, avec quatre précisions :

- **Une exception qui contient une adresse de métadonnées est acceptée, et cette adresse reste refusée.** Lu à la lettre, le point 7 interdisait de déclarer `100.64.0.0/10`, qui contient `100.100.100.200`, et `169.254.0.0/16`, alors que le point 4 et la réponse du propriétaire le prévoient. Une exception qui recouvre une autre plage du point 3 (`0.0.0.0/0` par exemple), ou qui est exactement une adresse de métadonnées, arrête le démarrage.
- **Les exceptions ne s'étendent pas aux tunnels.** Leur destination n'est pas la cible : ouvrir la boucle locale aux cibles ne l'ouvre pas à ce qu'un opérateur transfère. `TARGET_DENIED_CIDRS` vaut aussi pour eux.
- **Pour RDP et VNC, `session.target_refused` ne porte pas le compte** : ce proxy ne le connaît pas. L'événement porte la session, que l'audit du Broker relie au compte.
- **Sans fonction de connexion, Kerberos répond `ErrRDPKerberos`**, son erreur de configuration, et non `ErrInvalidTarget`.

L'événement `*.target_policy_loaded` est renvoyé jusqu'à ce que l'Audit Service l'accepte, sans retarder le démarrage : ce service peut démarrer après. La garde, elle, est en place dès le début.

**Mesuré**

- Table : chacune des 20 adresses IPv4 refusées, bornes de plage comprises, l'est aussi sous ses formes mappée, compatible, NAT64 (les deux préfixes) et 6to4 ; 20 adresses voisines ou privées restent permises.
- Terminal SSH, terminal web, SFTP du navigateur, VNC et RDP, chacun pour une adresse littérale et pour un nom, audit disponible ou non : **zéro connexion** reçue par l'écouteur témoin, un événement de refus, et un message sans adresse. De même, sans connexion reçue, pour un KDC, la rotation et la vérification du Vault.
- Un résolveur DNS qui change de réponse est essayé sur le `Dialer` commun, et non sur chaque chemin : le test de structure garantit que tous passent par lui.
- Sur huit processus réels, avec le client OpenSSH : session et rotation refusées, zéro connexion à la cible, politique et refus présents à l'audit. Une valeur illisible arrête chacun des trois services.
- 14 mutations du code, toutes détectées, dont : retirer `Control`, retirer le dépliage IPv6, inverser la priorité des variables, essayer l'adresse suivante, remettre un `net.Dial` dans un proxy.

**Additif du 30 décembre 2026 — les services d'un cluster ouverts un par un (ADR-0242, règle 16)**

Jusqu'ici, une plage de `TARGET_DENIED_CIDRS` l'emportait sur tout. **`TARGET_CLUSTER_SERVICES` ouvre, malgré elle, des services nommés par l'exploitant** : nom complet, port et adresse, par exemple `db.shop.svc.cluster.local:5432=10.43.7.9`.

- **Rien d'autre ne s'ouvre** : ni l'adresse seule, ni un autre port, ni un nom court. Le nom doit répondre l'adresse donnée, et c'est à elle qu'on se connecte ; sinon, refus `cluster_service_moved`.
- **Ce qui est toujours refusé le reste** : métadonnées, boucle locale, lien local. Une valeur qui les vise, l'espace d'OpenBastion ou l'API du cluster arrête le service au démarrage.
- **Les tunnels SSH n'en bénéficient pas**, comme pour les autres exceptions.
- La liste est dans le journal de démarrage et à l'audit, en entier ou par son empreinte si elle dépasse la place d'un détail.

Vide par défaut : rien ne change pour les installations existantes.

**Additif du 31 décembre 2026, ADR-0250 (a)** — *l'adresse d'une cible de site est jugée dans le site*

Quand un compte porte un site, le proxy ne se connecte pas à la cible : il demande la connexion à l'agent. La garde du centre ne peut donc pas la juger. **L'agent applique la même garde**, avec le même code, après la résolution du nom ; ses `TARGET_ALLOWED_CIDRS` et `TARGET_DENIED_CIDRS` sont les siennes. Sa liste locale s'y ajoute et ne peut que restreindre. `TARGET_DENIED_CIDRS` d'un proxy ne vaut pas pour un site : ces adresses sont celles d'un autre réseau.
