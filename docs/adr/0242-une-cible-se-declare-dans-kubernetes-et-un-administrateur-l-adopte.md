# ADR-0242 — Une cible se déclare dans Kubernetes, et n'ouvre aucun accès tant qu'un administrateur ne l'a pas adoptée

**Statut** `Accepté` · 30 décembre 2026 · accepté par le propriétaire du projet le même jour (« Accepter ADR-0242 »), avec les quatre choix recommandés en fin de document. Mise en œuvre commencée : incrément (a) livré, voir en fin de document.

**Contexte** — Le propriétaire du projet demande qu'une cible, hôte ou pod, puisse se déclarer depuis Kubernetes avec l'installation Helm, comme Traefik découvre ses routes. Aujourd'hui, chaque compte se crée à la main par `POST /vault/accounts`. Une seule partie est dynamique : un compte Kubernetes désigne ses pods par leurs étiquettes (ADR-0238).

La comparaison avec Traefik s'arrête à un point : lui publie une route, nous donnerions un accès privilégié. Qui écrit une déclaration ne doit pas décider, seul, où part un secret.

*Mesuré le 30 décembre 2026 sur k3s 1.34.2, par une sonde non livrée*

| Ce qui a été essayé | Résultat |
|---|---|
| Une personne qui a le rôle standard `edit` sur un espace de noms annote un pod ou un service | **Permis.** Toute personne qui déploie pourrait déclarer une cible |
| La même modifie une ressource d'un type nouveau (CRD) | Refusé, tant qu'un administrateur du cluster ne lui en donne pas le droit |
| Un compte qui peut seulement lister les pods lit une variable d'environnement en clair | **Oui.** Lire les annotations des pods, c'est aussi lire les mots de passe qu'ils portent |
| L'auteur d'une modification, vu dans l'objet | **Non attesté** : le nom affiché est choisi par le client (`the-administrator` a été accepté), et le vrai compte n'y figure pas |
| L'adresse écrite dans une ressource est changée | L'identifiant de l'objet reste le même ; seule sa génération avance |

*Relevé dans le code*

- **Aucun pod d'OpenBastion n'a de jeton du cluster** (ADR-0241, règle 6).
- **Le chart refuse toute cible dans les plages du cluster** (`TARGET_DENIED_CIDRS`, règle 9), et ce refus l'emporte sur toute exception (ADR-0222). Une base qui tourne dans le cluster n'est donc pas une cible possible.
- **L'adresse d'un compte ne se modifie pas** : il faut en créer un autre.
- **Le Vault n'écrit aucun événement d'audit à la création ni au retrait d'un compte**, contrairement à ses autres réglages.

**Décision**

*1. La déclaration*

1. **Un type de ressource, `OpenBastionTarget`**, dans l'espace de noms de l'équipe. Pas d'annotation. Le droit d'en écrire se donne à part, et n'est pas ajouté au rôle `edit`. Une équipe peut la livrer dans son propre chart Helm.

   ```yaml
   apiVersion: openbastion.com/v1alpha1
   kind: OpenBastionTarget
   metadata: { name: facturation-01, namespace: facturation }
   spec:
     protocol: ssh
     address: srv-fact-01.exemple.fr:22   # un hôte, dans le cluster ou non
     username: root
     description: Serveur de facturation
   ```

2. **Trois formes de cible, une seule par déclaration** :

   | Forme | Ce que l'équipe écrit | Ce qu'elle n'écrit pas |
   |---|---|---|
   | Un hôte (`address`) | nom ou adresse, port, protocole, utilisateur, base | — |
   | Un shell dans des pods (`pods`) | étiquettes, conteneur, commande | l'espace de noms, qui est toujours celui de la déclaration ; l'adresse et l'autorité du cluster, qui viennent des valeurs du chart |
   | Un service du cluster (`service`, incrément c) | nom et port d'un `Service` | l'espace de noms, comme ci-dessus |

3. **Aucun champ pour un secret, une clé d'hôte ou un certificat.** Kubernetes écarte les champs inconnus du type, et le Vault refuse une proposition qui en porte. Une identité proposée par le déclarant et acceptée d'un clic lui laisserait choisir le serveur qui reçoit le secret (ADR-0039). L'administrateur la relève ailleurs, comme aujourd'hui.

*2. Celui qui lit*

4. **Un nouveau service, `target-discovery`**, éteint par défaut. Il lit les déclarations et les remet au Vault, rien d'autre. Il n'a ni base, ni secret d'OpenBastion, ni accès aux cibles, ni port ouvert. Un seul exemplaire suffit : son absence ne touche aucune session.
5. **Il est le seul pod à recevoir un jeton du cluster**, court et lié à son pod. C'est une exception à la règle 6 d'ADR-0241, qui recevra un additif daté. Le jeton permet une chose : lire les `OpenBastionTarget` des espaces listés. Ni pods, ni services, ni secrets, et aucun `ClusterRole`.
6. **Les espaces de noms sont une liste fermée**, dans les valeurs du chart. Vide par défaut, sans joker, 64 au plus. Celui d'OpenBastion est refusé.
7. **Il remet chaque fois l'état complet d'un espace**, 200 déclarations au plus. Au-delà, l'espace entier est refusé et l'écran le dit : une liste coupée ferait croire à des disparitions. De même, un espace illisible n'est pas un espace vide.

*3. La proposition*

8. **Le Vault garde des propositions, dans une table à part.** Une proposition n'est pas un compte : elle n'apparaît dans aucun catalogue, aucune politique ne s'y applique, aucune session ne peut la viser.
9. **Le Vault ne croit pas `target-discovery`.** Il n'admet que cette identité sur sa route interne, vérifie la liste des espaces, et revalide chaque champ comme à la création d'un compte, garde d'adresse comprise. Un `target-discovery` compromis peut proposer du faux ou en faire disparaître ; il ne peut ni créer un compte, ni en lire, ni en modifier un.
10. **Le texte du déclarant est affiché comme tel** : « déclaré par l'espace `facturation` ». Longueurs bornées, caractères de contrôle refusés. Aucun nom de personne : Kubernetes ne l'atteste pas dans l'objet. Le journal d'audit du cluster, lui, le connaît.

*4. L'adoption*

11. **Un administrateur adopte une proposition**, avec le même droit que pour créer un compte. L'adresse, le protocole et l'utilisateur viennent de la proposition. Il donne le secret, l'identité de la cible et les réglages du compte. Qui peut ensuite s'en servir reste affaire de politiques.
12. **Il adopte ce qu'il a lu.** Sa demande porte l'empreinte de la proposition affichée. Si elle a changé entre-temps : `409`, rien n'est créé.
13. **Il peut l'écarter.** Elle ne revient que si son contenu change.
14. **Le compte adopté ne suit pas la déclaration.** Modifiée, elle redevient une proposition ; le compte garde son adresse. Disparue, le compte est signalé « sans déclaration » et continue de marcher (point 3 en fin de document).
15. **L'audit d'abord** : proposition, changement, disparition, adoption et mise à l'écart sont écrits avant d'avoir effet. La création et le retrait d'un compte le deviennent aussi, par n'importe quelle voie : ce manque est corrigé ici. Une proposition inchangée n'écrit rien.

*5. Une cible à l'intérieur du cluster (incrément c)*

16. **Une exception nommée, donnée par l'exploitant et jamais par la déclaration** : une liste de services, avec espace, nom et port. Deux barrières s'ouvrent pour eux seuls : la garde d'adresse, pour ce nom exact, et la règle réseau, vers les pods choisis. L'espace d'OpenBastion et l'API du cluster restent refusés sans exception. ADR-0222 recevra un additif : aujourd'hui, une plage refusée l'emporte sur tout.

*6. L'installation*

17. **Le type `OpenBastionTarget` est un fichier à part du chart**, appliqué par un administrateur du cluster. Il vaut pour tout le cluster, donc pour toutes les installations qu'il porte (ADR-0239), et Helm ne met pas à jour les types qu'il installe.
18. **Le chart crée le droit de lecture dans chaque espace listé.** Celui qui installe doit donc avoir ce pouvoir dans ces espaces. Sinon, le guide donne le fichier à remettre à leur responsable.

*7. Incréments*

| | Contenu | Preuve exigée |
|---|---|---|
| (a) | Vault : propositions, adoption, audit de la création et du retrait d'un compte ; Gateway ; écran d'administration | une proposition n'ouvre rien ; une adoption périmée est refusée ; audit absent, rien ne change ; toute autre identité refusée |
| (b) | `target-discovery`, le type de ressource, le chart, le guide | sur un vrai k3s : déclarer, adopter, ouvrir une session ; le jeton ne lit ni pod, ni secret, ni autre espace ; une panne du cluster ne fait rien disparaître |
| (c) | Services du cluster comme cibles | le service nommé est joint ; un autre service, un autre port, un nom qui change de réponse et l'espace d'OpenBastion sont refusés |

Chaque incrément a ses contre-épreuves : sans chacune des règles 5, 7, 9, 12, 15 et 16, un test échoue.

**Conséquences**

- (+) Une équipe déclare ses cibles avec son application, dans son dépôt, et l'administrateur les reçoit prêtes à vérifier.
- (+) Aucun nouveau chemin vers un accès : le seul geste qui en ouvre un reste celui d'un administrateur.
- (+) La création et le retrait d'un compte entrent dans l'audit du Vault.
- (−) **Ce n'est pas automatique de bout en bout** : une personne agit pour chaque cible. Pour cent serveurs, cent adoptions.
- (−) Un service, une table et un jeton du cluster de plus à surveiller.
- (−) Une personne autorisée à déclarer peut proposer une adresse trompeuse. L'administrateur est la seule barrière avant l'adoption ; l'identité épinglée en est une seconde.
- (−) Une déclaration retirée ne ferme pas l'accès. Retirer le compte reste un geste.
- (−) Qui administre le cluster peut modifier les déclarations et `target-discovery`. Il est déjà dans le périmètre de confiance (ADR-0241).
- (−) Kubernetes seulement. Une installation Docker Compose n'y gagne rien, sauf l'audit.
- (−) Ce n'est pas un inventaire : on ne cherche pas les hôtes du réseau, ni les comptes d'un serveur.

**Alternatives envisagées**

- **Des annotations sur les pods et les services, comme Traefik** : plus simple à écrire. Mais le rôle `edit` suffit à les poser, et les lire donne accès aux variables d'environnement des pods.
- **Activer automatiquement ce qui entre dans des limites fixées** : épargne le geste, mais un secret partagé partirait vers une adresse choisie par un tiers, sans identité vérifiée. Possible plus tard pour les comptes à certificat SSH (ADR-0226), sans secret stocké, dont la cible présente un certificat d'une autorité déjà épinglée (ADR-0048).
- **Le Vault lit lui-même le cluster** : pas de service de plus, mais celui qui détient tous les secrets recevrait un jeton du cluster et un chemin vers son API.
- **Le Kubernetes Proxy lit les déclarations** : il joint les cibles et tient des sessions. Il aurait alors les deux bouts, et devrait tourner même sans compte Kubernetes.
- **Une commande lancée à la main ou par Helm, sans service** : aucun jeton permanent. Mais rien ne voit un changement entre deux lancements, et la commande porterait les droits d'un administrateur. À préférer si le service de plus est refusé.
- **Une liste de cibles dans les valeurs du chart** : un seul fichier pour toutes les équipes, tenu par celui qui installe. Le chart peut déjà porter des `OpenBastionTarget`.
- **Un opérateur complet**, qui crée comptes et politiques : la source de vérité des accès passerait au cluster.

**Confirmé par le propriétaire du projet, 30 décembre 2026**

1. **Un service de plus, `target-discovery`**, avec un jeton du cluster limité à la lecture des déclarations.
2. **L'adoption toujours faite par une personne.**
3. **Déclaration retirée ou modifiée : signaler, sans suspendre.** L'adresse et l'identité du compte n'ont pas bougé, et une suspension permettrait à une équipe de couper un accès d'urgence.
4. **Les services du cluster en dernier (incrément c)**, avec un assouplissement étroit d'ADR-0222.

**Précisions de l'incrément (a), 30 décembre 2026** — livré : le Vault garde les propositions, un administrateur les adopte ou les écarte dans l'Admin UI (**Accès privilégiés → Cibles déclarées**), et créer ou retirer un compte s'écrit d'abord à l'audit, par toutes les voies. **Rien ne lit encore le cluster** : `target-discovery` arrive avec l'incrément (b), et aucun espace n'est autorisé par défaut.

Choix renversables :

- **Le Vault reçoit un code pour ce qui ne va pas, jamais un texte** : l'écran traduit une liste fermée, et rien d'écrit par l'équipe ne sert de message d'erreur.
- **Une déclaration refusée ne montre que la raison.** Le reste n'a pas été relu, il n'est donc ni gardé, ni affiché.
- **L'empreinte couvre aussi le cluster** pour une cible de pods. Si l'exploitant change son adresse ou son autorité, ce qui avait été lu n'est plus ce qui serait créé : `409`.
- **Lister demande le droit de lister les comptes ; écarter, celui d'en créer n'importe lequel.** Adopter se vérifie sur l'identifiant choisi, comme une création.
- **Redire la cible en adoptant est refusé (`400`)**, au lieu d'être ignoré.
- **Adopter une déclaration modifiée crée un second compte**, et le lien passe à celui-ci. L'écran le dit : l'ancien reste à retirer.
- **Une création refusée n'est pas auditée**, comme avant. Une création auditée qui échoue ensuite écrit un second événement, en échec.

**Conséquence pour les installations existantes** : sans Audit Service, un compte ne se crée ni ne se retire plus (`503`). Le compte de démonstration d'un Vault lancé à la main attend une minute que l'Audit Service réponde.

**Prouvé** par processus réels sous mTLS et sur PostgreSQL 16 (`TestPostgresFlow_ATargetDeclaredInKubernetes_IsAdoptedByAPerson_NeverByWhoDeclaresIt`) : aucune autre identité ne déclare, et `target-discovery` est refusé partout ailleurs dans le Vault ; aucun secret ne sort pour une proposition ; adoption périmée refusée ; Audit Service arrêté, rien ne change ; l'ordre exact des événements. **Contre-épreuves** : 25, toutes détectées, dont les règles 7, 9, 12 et 15. Deux avaient d'abord survécu : une comparaison redondante, retirée, et le verrou de ligne, que son test ne voyait que par chance ; il en a maintenant un qui attend le verrou.

**Limites** : l'écran est éprouvé avec une API simulée, pas encore d'un vrai cluster à une session (incrément (b)).

**Précisions des incréments (b) et (c), 30 décembre 2026** — livrés ensemble. ADR-0242 est complet.

Choix renversables :

- **`target-discovery` relit tout, toutes les 30 s**, au lieu de suivre les changements : son jeton n'a ainsi que le verbe `list`. Un changement est vu au plus tard à la lecture suivante.
- **Ni port, ni sonde.** Une sonde demanderait un port ou un fichier de plus. L'écran dit la date de la dernière lecture de chaque espace, et ce qui l'empêche.
- **Toute lecture incomplète est un échec** : liste coupée, plus de 200 déclarations, autre type, autre version, déclaration d'un autre espace, redirection. Il n'en sort jamais une liste vide.
- **L'exploitant donne aussi l'adresse du service** (`clusterIP`), ce que la règle 16 ne disait pas. Le nom seul ne suffit pas : l'équipe qui tient l'espace choisit ce qu'il répond. Un nom qui répond une autre adresse est refusé (`cluster_service_moved`), et le nom est demandé en entier, sans la liste de recherche du pod. En contrepartie, un service recréé doit être corrigé dans les valeurs, sauf si son `clusterIP` est fixé ; un service sans adresse propre ne peut pas être ouvert.
- **Une équipe déclare un service de son espace par `service: {name, port}`**, jamais par son nom DNS : `address` avec le nom d'un service ouvert est refusé, sinon un autre espace pourrait le proposer.
- **Le schéma du type refuse tôt** deux formes, un champ inconnu envoyé par `kubectl`, un protocole absent. Le Vault relit tout de même.
- **Le nom du droit créé dans un espace porte celui de l'installation** : deux installations peuvent lire le même espace.

**Prouvé sur un vrai k3s** (`TestHelmDiscovery_ATargetDeclaredInTheClusterIsAdoptedAndOpened`, en CI) : une équipe sans le droit ne déclare pas ; déclarée, adoptée par l'API publique, la cible ouvre une session SSH enregistrée sur un service du cluster. Le jeton liste les déclarations de deux espaces, et rien d'autre. Chemin vers l'API coupé, puis droit retiré : tout reste affiché, l'écran le dit, et une session s'ouvre pendant la coupure. Un autre service, un autre port, l'adresse sans le nom, le nom court, un service d'OpenBastion et l'API du cluster sont refusés, et inscrits à l'audit ; un service recréé l'est aussi. Les règles réseau disent la même chose que la garde. La désinstallation laisse les déclarations.

**Contre-épreuves** : 44, toutes détectées. Une avait d'abord survécu : un contrôle redondant de l'adresse du cluster, retiré.

**Limites** : le terminal d'un pod déclaré n'a pas été rejoué de l'adoption à la session ; seule sa proposition l'est. Le service opéré est SSH : les autres protocoles passent par la même garde, sans essai propre sur un cluster. k3s seulement.
