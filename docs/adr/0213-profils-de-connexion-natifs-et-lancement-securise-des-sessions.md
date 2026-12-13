# ADR-0213 — Les profils de connexion natifs ne contiennent aucun ticket et le lancement réutilise le Broker

**Statut** `Proposé` · 13 décembre 2026 · en attente du go explicite du propriétaire ; cet ADR n'autorise pas à lui seul l'implémentation.

**Contexte** — OpenBastion sait déjà établir une session SSH à l'aide de `POST /sessions/{sessionId}/connect` : le Session Broker émet un ticket à usage unique consommé par le proxy (ADR-0134). Le User Portal expose le catalogue et les parcours de session (ADR-0161, ADR-0183 à ADR-0185, ADR-0196). Il manque un contrat commun pour télécharger un profil utilisable par un client natif et lancer une session sans demander à l'opérateur de recopier manuellement les paramètres du proxy.

Le risque est de confondre un profil de connexion réutilisable avec une capacité d'accès. Un fichier qui embarque un ticket, un bearer token, un secret cible ou un mot de passe mémorisé devient un artefact d'accès volable. Les clients natifs ont en outre des capacités différentes : OpenSSH peut demander le ticket au prompt d'authentification ; les clients RDP/VNC et les clients tiers ne partagent pas nécessairement le même mécanisme sûr de remise d'un ticket.

Invariants touchés : ADR-0003 (les secrets ne traversent jamais le control plane), ADR-0008 (enregistrer ou refuser), ADR-0010 (identité interne mTLS), ADR-0018 (révocation réelle), ADR-0067 (approbation avant connexion), ADR-0134 (ticket SSH à usage unique), ADR-0162 (visualiseur partagé) et ADR-0170 (transferts via le proxy).

**Décision**

1. **Un profil décrit un chemin, il n'accorde aucun accès.** Un fichier natif peut contenir uniquement des paramètres non secrets : identifiant opaque de la ressource ou de la session, protocole, endpoint et port du proxy déclarés par OpenBastion, options de présentation compatibles et version du format. Il ne contient jamais de mot de passe, clé privée, credential cible, bearer token, refresh token, ticket de connexion, scope Vault, grant MFA, cookie de session ni secret réutilisable.
2. **La session reste créée et autorisée par les parcours existants.** L'utilisateur s'authentifie auprès de la Gateway ; la Gateway dérive l'identité du bearer vérifié ; le Session Broker vérifie l'état de la session, les politiques, la durée, l'approbation éventuelle et l'enregistrement requis. Le générateur de profil ne décide pas de l'autorisation et ne crée pas de session privilégiée en contournant le Broker.
3. **Le ticket est émis au moment du lancement.** Le client authentifié demande au Broker la connexion de la session existante par le contrat `connect` ; le Broker demande au proxy propriétaire un ticket opaque à usage unique, borné par l'expiration de la session. Le ticket est remis au client uniquement par un canal de lancement éphémère, jamais écrit dans le profil téléchargé. La consommation est atomique côté proxy ; expiration, rejeu, révocation, mauvais protocole, mauvaise session ou mauvais proxy sont refusés.
4. **Pas de nouveau microservice dans ce lot.** Le rendu des formats est une responsabilité de présentation isolée dans un paquet Go réutilisable, appelé depuis la Gateway après autorisation. Le Session Broker demeure l'unique autorité de création, d'émission et de révocation des tickets. Aucun service `connection-launcher` autonome, nouvelle base ou nouveau bus n'est introduit sans preuve ultérieure qu'une frontière de déploiement distincte est nécessaire.
5. **Formats natifs, avec capacités déclarées.**
   - SSH : profil OpenSSH (`ssh_config`) et, si nécessaire, script de lancement sans secret. L'hôte et le port sont ceux du SSH Proxy. Le ticket est présenté au prompt d'authentification décrit par ADR-0134 ; il n'est jamais un argument de commande, une variable d'environnement ou un contenu de fichier.
   - RDP : fichier `.rdp` ne contenant que l'endpoint du RDP Proxy et les paramètres non secrets pris en charge. Le ticket n'est jamais placé dans `password 51:`, dans un champ d'identifiants mémorisés ni dans une ligne de commande. Le lancement natif n'est activé que si le proxy et le client ont un échange d'authentification à ticket démontré par un test d'interopérabilité ; sinon, le Desktop Client est le lanceur requis.
   - VNC : aucun profil ne pointe vers l'adresse de la cible. Le lancement passe par le chemin proxy VNC/RDP effectivement supporté et testé. Si le client natif ne peut pas remettre le ticket sans le persister, le Desktop Client assure le handoff.
   - Remmina et autres clients : un profil n'est publié que si les tests démontrent qu'il ne sauvegarde aucun secret et qu'il rejoint exclusivement l'endpoint proxy. Les extensions propres à OpenBastion restent versionnées et documentées ; elles ne prétendent pas être des formats tiers.
6. **Formats OpenBastion.** Un conteneur de profil propre au projet (extension proposée `.obconn`) peut décrire le protocole, la ressource, la version de schéma et les préférences du client. Il est déclaratif, non exécutable par défaut et dépourvu de capacité d'accès. Les fichiers `.obconn` sont validés strictement (taille, version, champs autorisés, rejet des champs inconnus) avant traitement par le Desktop Client.
7. **Desktop Client comme adaptateur de lancement.** Le client Tauri pourra s'authentifier par OIDC avec PKCE, demander le ticket à la Gateway, le transmettre au client natif par un mécanisme éphémère adapté au protocole (entrée standard, canal local authentifié ou prompt interactif), puis effacer les buffers qu'il contrôle. Il ne conserve ni mot de passe cible ni ticket réutilisable. Les secrets ne sont jamais passés en arguments de processus, variables d'environnement, URI, fichiers temporaires ou presse-papiers.
8. **Endpoint et routage contrôlés.** Les endpoints de proxy proviennent de la configuration serveur autorisée, jamais d'un champ de fichier modifiable par l'utilisateur. Le profil ne peut pas fournir une adresse cible, un proxy arbitraire, un port arbitraire, un argument de commande libre ou une option désactivant la vérification TLS/clé d'hôte. Les proxies et les contrôles réseau empêchent tout chemin direct vers la cible.
9. **Audit fail-closed.** La demande de profil, son téléchargement, l'émission du ticket, son refus, sa consommation, son expiration et sa révocation sont des événements distincts, corrélés à l'utilisateur vérifié, la session, la ressource, le protocole et le proxy propriétaire. L'événement préalable exigé par les invariants d'audit est acquitté avant de servir le fichier ou d'autoriser la connexion ; en cas d'indisponibilité de l'audit, le parcours échoue fermé. Les tickets, tokens et secrets ne figurent jamais dans l'audit, les traces, les métriques ou les journaux.
10. **Contrat public et intégration portail.** La Gateway expose le téléchargement du profil d'une session déjà autorisée, avec une liste blanche de formats disponibles pour le protocole et la plateforme. Le contrat renvoie le type MIME, le nom de fichier déterminé côté serveur et le contenu du profil ; il ne renvoie pas de ticket dans ce téléchargement. Le User Portal présente « Télécharger le profil » et « Ouvrir avec OpenBastion » uniquement pour les combinaisons réellement supportées. La route exacte, les schémas REST/gRPC et les événements seront ajoutés aux contrats existants avant l'implémentation.
11. **Compatibilité et disponibilité déclarées.** L'interface ne propose jamais une extension sur la seule base de son nom. Chaque combinaison protocole / client / système doit avoir un test d'interopérabilité et une déclaration de capacité. Une fonctionnalité non testée reste indisponible ou passe par le Desktop Client ; aucun faux succès ni fichier simulé en production (ADR-0195).
12. **Révocation et durée de vie.** Le profil peut être conservé, mais il ne prolonge pas la session et ne permet pas de la reprendre après expiration ou révocation. Chaque lancement obtient une nouvelle autorisation et un nouveau ticket. La fermeture de la session invalide les tickets associés selon ADR-0018.
13. **Pas de dépendance à WALLIX.** Les formats, schémas, noms, interfaces et implémentations OpenBastion sont conçus indépendamment à partir des spécifications publiques des clients concernés. Aucun format propriétaire, code, marque, comportement non documenté ou élément protégé de WALLIX n'est reproduit.

**Conséquences**

- (+) L'opérateur peut télécharger un profil natif sans recevoir le secret du compte privilégié ; les paramètres réseau ne sont plus à recopier.
- (+) Les tickets conservent le cycle de vie déjà éprouvé par le Broker et les proxies ; le fichier réutilisable n'est pas une capacité d'accès.
- (+) Le rendu des profils est testable comme paquet isolé sans ajouter une nouvelle frontière de confiance ni un service déployable.
- (+) Le même modèle couvre SSH, RDP, VNC et les futurs protocoles, tout en laissant chaque client déclarer ses capacités réelles.
- (−) Un profil seul ne garantit pas un lancement « un clic » : certains clients exigent une saisie interactive ou le Desktop Client pour recevoir le ticket sans le persister.
- (−) Le format `.rdp` ne sera pas activé tant que l'authentification à ticket du RDP Proxy et son handoff natif ne sont pas prouvés de bout en bout ; aucune insertion du ticket dans les champs de mot de passe n'est admise.
- (−) Le format `.obconn` et le client Tauri nécessitent une spécification de schéma, une politique de mise à jour et une validation stricte des entrées avant leur livraison.
- (−) Les profils natifs et les paramètres de proxy varient selon les versions de clients ; la matrice de compatibilité doit être maintenue.
- (−) Cet ADR ne crée pas un nouveau service, ne définit pas encore les routes exactes ni les migrations PostgreSQL et ne rend pas disponibles des protocoles dont les proxies ou mécanismes d'authentification ne sont pas implémentés.
- (−) Les tests doivent prouver l'absence de secrets dans les fichiers, arguments, variables, logs et fichiers temporaires, ainsi que l'impossibilité d'atteindre directement une cible.

**Alternatives envisagées**

- **Mettre le ticket à usage unique dans le fichier téléchargé** : rejeté ; le fichier devient un bearer capability copiable, archivable et rejouable avant consommation, même si sa durée de vie est courte.
- **Mettre le ticket dans la ligne de commande, une variable d'environnement ou un fichier temporaire** : rejeté ; ces canaux sont exposés aux outils d'inspection, aux journaux, aux sauvegardes et aux autres processus locaux.
- **Créer immédiatement un microservice Connection Launcher** : rejeté ; le rendu est une fonction de présentation et le Broker possède déjà les responsabilités de cycle de vie du ticket. Une nouvelle frontière de déploiement n'est pas justifiée à ce stade.
- **Faire télécharger un fichier contenant le mot de passe ou la clé privée cible** : rejeté par ADR-0003 ; cela expose le secret à l'opérateur et contourne le Vault et le proxy.
- **Faire pointer les fichiers directement vers les cibles** : rejeté ; cela contourne l'autorisation, l'enregistrement, l'audit et la révocation d'OpenBastion.
- **Forcer tous les clients tiers à accepter le même mécanisme de ticket** : rejeté ; les clients n'ont pas les mêmes mécanismes d'authentification. Les capacités sont activées uniquement après preuve d'interopérabilité.
- **Utiliser un protocole ou un format propriétaire tiers** : rejeté ; OpenBastion conserve des formats originaux et des adaptateurs fondés sur des interfaces publiques.

**Références**

- ADR-0003 — Les secrets ne traversent jamais le control plane.
- ADR-0008 — Enregistrer ou refuser une session.
- ADR-0010 — mTLS interne et identité issue du certificat.
- ADR-0018 — La terminaison réelle côté proxy.
- ADR-0067 — Approbation d'une session et ticket de demande.
- ADR-0134 — Client SSH standard et ticket à usage unique.
- ADR-0161 — Self-service des comptes utilisables et des sessions.
- ADR-0162 — Visualiseur partagé entre Admin UI et User Portal.
- ADR-0170 — Transferts du portail via SFTP et le proxy SSH.
- ADR-0183 — Navigation adressable du User Portal.
- ADR-0185 — User Portal servi par la Gateway.
- ADR-0195 — Aucun écran simulé dans la construction de production.
- ADR-0196 — Accueil du User Portal par les ressources, favoris et reprise.
- `docs/api/rest/openapi.yaml`
- `docs/api/grpc/README.md`
