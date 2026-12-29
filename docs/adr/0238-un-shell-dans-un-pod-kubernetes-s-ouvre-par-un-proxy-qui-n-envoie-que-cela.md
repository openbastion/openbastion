# ADR-0238 — Un shell dans un pod Kubernetes s'ouvre par un proxy dédié, qui n'envoie rien d'autre au cluster

**Statut** `Accepté` · proposé et accepté le 27 décembre 2026 par le propriétaire du projet (« Accepter ADR-0238 »), avec les cinq propositions de fin de document ; incrément (a) mis en œuvre à partir du même jour, (b) et (c) le 29 décembre 2026. Demande d'origine : « ADR Kubernetes Proxy » · catégorie : Proxy Kubernetes

**Contexte** — La feuille de route prévoit un Kubernetes Proxy en v0.0.1. Relevé le 27 décembre 2026 : aucun code, aucun ADR dédié, et le mot n'apparaît dans aucun service. Aujourd'hui, `kubectl exec` échappe donc au bastion : pas d'enregistrement, et un fichier `kubeconfig` sur chaque poste.

Le reste existe. Le terminal web (ADR-0201) sait relier un navigateur à un shell enregistré ; le Database Proxy (ADR-0237) montre comment ajouter une famille de cibles.

**Ce qui a été mesuré avant d'écrire** (sonde non livrée, k3s v1.34.2 et v1.35.0 dans Docker ; en 1.35, seul le contrôle des droits a pu être essayé, le nœud ne démarrant pas sur cette machine)

| Question | Constat |
|---|---|
| Quel droit faut-il pour ouvrir un shell par WebSocket ? | En 1.34, **`get` sur `pods/exec` suffit** : un rôle qui paraît en lecture seule exécute comme `root`. En 1.35, `create` est exigé en plus. Un rôle qui marche sur les deux donne `get` et `create` |
| **Couper la connexion arrête-t-il le programme ?** | **Non.** Un programme lancé dans le shell tourne encore après la coupure, avec ou sans terminal, fermeture propre ou brutale (6 essais sur 6). Ctrl-C, lui, l'interrompt |
| Retirer le droit ferme-t-il un shell ouvert ? | Non. Rôle retiré, jeton supprimé, compte de service supprimé : le shell déjà ouvert répond toujours. Seule une nouvelle ouverture est refusée |
| Que gagne-t-on en entrant dans un pod ? | **Les droits du pod.** Son jeton se lit dans un fichier et marche depuis l'extérieur du cluster : avec un pod très privilégié, tous les secrets du cluster |
| Un droit peut-il viser un seul pod ? | Oui, par son nom (`resourceNames`). Un autre pod du même espace est refusé |
| Le nom suffit-il à désigner un pod ? | Non. Un pod supprimé et recréé garde son nom, avec un autre identifiant et peut-être un autre contenu |
| Peut-on relier l'audit du cluster au nôtre ? | Oui. Kubernetes reprend l'en-tête `Audit-ID` qu'on lui envoie, et note l'agent client |
| Peut-on connaître les droits d'un jeton ? | Oui, il peut les demander lui-même (`SelfSubjectRulesReview`), pour un espace à la fois. La réponse peut se dire incomplète |
| Durée minimale d'un jeton temporaire ? | 10 minutes |
| Combien coûte une ouverture ? | 46 ms en médiane pour ouvrir, exécuter `true` et fermer (20 essais, en local) |

ADR et invariants touchés : ADR-0003 (secret du Vault au proxy seulement), ADR-0008 (enregistrer ou refuser), ADR-0009, ADR-0010, ADR-0018 (couper), ADR-0039 et ADR-0048 (reconnaître la cible), ADR-0130 (point 4 : disponible après preuve), ADR-0201, ADR-0222, ADR-0223, ADR-0228. Aucun n'est assoupli ; le point 14 dit ce que « couper » ne peut pas faire ici.

**Décision**

*Le périmètre*

1. **Une seule chose : un shell interactif dans un conteneur qui existe**, depuis le terminal web des deux consoles. Le proxy n'envoie au cluster que trois sortes de requêtes, écrites dans son code : lire un pod (ou la liste du point 8), demander les droits du jeton, ouvrir `exec`.
2. **Pas de relais de l'API Kubernetes.** Ni `kubectl` natif, ni `port-forward`, ni `cp`, ni journaux, ni conteneur de débogage, ni création de pod. Chacun demande un autre ADR. Un relais de l'API aurait à filtrer un grand nombre d'opérations, dont certaines permettent d'en obtenir d'autres.
3. **Un nouveau service, `kubernetes-proxy`**, éteint par défaut (`KUBERNETES_ENABLED`). Il a sa propre identité mTLS : le Vault peut ainsi ne remettre un jeton de cluster qu'à lui, et l'installation le placer seul près de l'API du cluster. Il réutilise le pipeline commun (`pkg/proxycore`), le contrat du terminal web (`pkg/terminalstream`), la garde d'adresse (`pkg/targetdial`) et la bibliothèque WebSocket déjà présente. **Aucune dépendance nouvelle** : pas de `client-go`.
4. **Une session comme les autres** : mêmes demande, droits, approbations, conditions, réévaluation, échéance et terminaison. Rattachement d'ADR-0201 : ticket à usage unique, demandeur seul. **Break-glass refusé**, comme pour un écran ou une base.

*Le compte*

5. **Un protocole de compte, `kubernetes`** :

   | Champ | Contenu |
   |---|---|
   | adresse et port | l'API du cluster |
   | autorité et nom | point 6 |
   | espace (`namespace`) | un seul |
   | pod | un nom exact, ou une sélection par étiquettes (incrément b) |
   | conteneur | obligatoire |
   | shell | une commande et ses arguments, `/bin/sh` par défaut |
   | secret | le jeton d'un compte de service |

   Rien de cela ne vient du navigateur. Certificat client, mot de passe, fichier `kubeconfig` et greffon d'authentification sont refusés : Kubernetes ne sait pas révoquer un certificat client, et un `kubeconfig` peut nommer un programme à exécuter.
6. **L'autorité du cluster est épinglée, avec le nom du serveur.** Pour RDP, VNC et les bases, on épingle le certificat lui-même. Ici ce serait fragile : plusieurs serveurs d'API ont chacun le leur, et ils se renouvellent seuls. C'est la règle d'ADR-0048, appliquée à TLS : autorité exacte, nom exact, usage « serveur », jamais les autorités du système. TLS 1.2 au moins, sans option pour passer outre, et toute redirection est refusée. Le jeton ne part qu'après.
7. **Le jeton doit pouvoir peu.** À l'ouverture, le proxy demande au cluster ce que ce jeton permet dans l'espace. Au-delà de lire des pods, d'ouvrir `exec` et des lectures que Kubernetes donne à tous, **la session est refusée**. L'opérateur ne tient jamais ce jeton ; ce contrôle limite les dégâts si le proxy ou le Vault est compromis. Si le cluster dit sa réponse incomplète, la session s'ouvre et l'audit le note.

*Quel pod*

8. **Le nom exact d'abord** (incrément a), pour les pods à nom stable. La **sélection par étiquettes** ensuite (b) : le proxy liste, l'opérateur choisit dans cette liste, et le proxy vérifie que le choix en fait partie. Le jeton doit alors ouvrir `exec` dans tout l'espace : c'est l'espace, et non l'étiquette, qui devient la vraie frontière. L'écran d'administration le dit.
9. **Le pod ouvert est celui qui a été vérifié.** Le proxy lit le pod, ouvre `exec`, relit le pod, et ne transmet aucune touche avant d'avoir retrouvé le même identifiant. Sinon, il ferme.
10. **Un conteneur qui touche au nœud est refusé par défaut** : mode privilégié, espaces du nœud (`hostPID`, `hostIPC`, `hostNetwork`), répertoire du nœud monté (`hostPath`). En sortir revient à prendre la machine. Un réglage du compte l'autorise, sous un droit propre (`vault:account:kubernetes-node-access`), écrit à l'audit avant d'avoir effet.
11. **Le compte de service du pod est montré et audité.** Le proxy ne peut pas dire ce que ce compte permet ; il écrit son nom dans l'événement d'ouverture, et l'écran d'administration prévient que l'opérateur en obtient les droits.

*Pendant et après*

12. **Même enregistrement que le terminal SSH** : chaque ligne validée est acquittée par le Command Recorder avant que l'Entrée parte (ADR-0008). Recorder muet : la session ne s'ouvre pas, ou se coupe. Mêmes bornes de débit et de taille qu'en ADR-0201.
13. **L'audit du cluster porte notre identifiant de session**, dans `Audit-ID` et dans l'agent client. Un auditeur relie ainsi les deux journaux, alors que le cluster ne voit qu'un compte de service.
14. **Couper est un effort, pas une garantie, et le bastion le dit.** À l'échéance, à la révocation ou à la fermeture de l'onglet, le proxy cesse aussitôt de transmettre la frappe et la sortie, envoie Ctrl-C puis Ctrl-D, attend 2 s l'état de fin, puis ferme. L'opérateur n'a plus d'accès dans tous les cas. Mais si l'état de fin n'est pas arrivé, un programme peut tourner encore : l'événement `session.process_may_remain` le dit, avec le pod et le conteneur. Un programme mis en arrière-plan peut aussi survivre à une fin normale ; rien ne le signale.
15. **Politiques de commande** (ADR-0228) : pas dans l'incrément (a), où le Vault refuse d'en poser une. L'incrément (c) sort ce garde-fou du proxy SSH vers un paquet commun, sans changer ses règles.

```mermaid
sequenceDiagram
    participant N as Navigateur
    participant G as Gateway
    participant P as Kubernetes Proxy
    participant V as Password Vault
    participant R as Command Recorder
    participant K as API du cluster
    N->>G: ticket à usage unique
    G->>P: rattachement
    P->>V: octroi à usage unique
    V-->>P: cluster, autorité, pod, jeton
    P->>K: TLS, autorité et nom vérifiés
    P->>K: droits du jeton, puis lecture du pod
    P->>K: exec (Audit-ID = session)
    P->>K: relecture du pod
    alt même pod
        loop chaque ligne
            N->>P: frappe
            P->>R: ligne
            R-->>P: acquitté
            P->>K: Entrée
            K-->>N: sortie, par le proxy
        end
    else pod remplacé
        P-->>N: refus, rien n'a été transmis
    end
```

**Mise en œuvre, en trois incréments**

| Incrément | Contenu | Preuve attendue |
|---|---|---|
| (a) | Vault, Broker, service, Gateway, terminal des deux consoles, pod désigné par son nom | vrai k3s, processus réels sous mTLS, vrai navigateur ; recorder arrêté : aucune ligne ne part |
| (b) | sélection par étiquettes et choix du pod | un pod hors sélection refusé, même nommé à la main dans la requête |
| (c) | politiques de commande | les tests d'ADR-0228 rejoués dans un pod |

Dans chaque incrément : autorité ou nom faux refusé avant l'envoi du jeton ; jeton trop large refusé ; pod remplacé entre la lecture et l'ouverture ; conteneur privilégié refusé ; jeton canari absent de toutes les sorties ; session révoquée pendant un programme, avec et sans programme survivant ; messages du cluster soumis au fuzzing.

**Conséquences**

- (+) Attendu, non mesuré puisque rien n'est mis en œuvre : plus de `kubeconfig` sur les postes pour ouvrir un shell, et des commandes enregistrées sous le nom d'une personne.
- (−) **Entrer dans un pod donne les droits de ce pod.** Un opérateur peut copier son jeton et s'en servir hors du bastion, sans enregistrement, tant que le jeton vit. Remède, côté cluster : ne pas monter de jeton (`automountServiceAccountToken: false`) et lui donner peu de droits.
- (−) **Un programme peut survivre à la coupure** (point 14). Seul le cluster peut l'arrêter, en supprimant le pod.
- (−) Le jeton stocké ne tourne pas seul : compte en `manual`. Un jeton par session, tiré par le Vault, serait mieux ; un autre ADR.
- (−) Seul ce que l'opérateur valide par Entrée est enregistré comme commande ; ce que lance un script ne l'est pas, comme en SSH.
- (−) Une image sans shell ne s'ouvre pas.
- (−) Un service de plus à déployer, à superviser et à mettre à jour.
- (−) Un cluster dont l'API n'est pas joignable depuis le bastion attend les agents (ADR-0102 et suivants), encore proposés.
- (−) Aucun cluster géré (EKS, GKE, AKS) ni OpenShift n'a été essayé.

**Alternatives envisagées**

- **Relayer toute l'API, pour garder `kubectl`** : confort maximal, mais le bastion devrait comprendre chaque opération pour la juger, et créer un pod suffit à obtenir les droits d'un autre compte. Pourra suivre, limité à `exec`.
- **Mettre Kubernetes dans le proxy SSH** : évite un service, mais ce proxy est exposé aux postes sur son port SSH ; une faille y donnerait aussi les clusters.
- **Un `sshd` dans les pods** : marche aujourd'hui sans rien écrire, mais oblige à modifier chaque image et à gérer des comptes dans des conteneurs jetables.
- **`client-go`** : la bibliothèque officielle, mais elle lit l'environnement et les `kubeconfig`, et tire de nombreux modules pour trois requêtes.
- **Épingler le certificat du serveur**, comme RDP : casse au premier renouvellement, et derrière un répartiteur dont les serveurs ont chacun leur certificat.
- **Ouvrir un second `exec` pour tuer les programmes restants** : suppose `kill` et `ps` dans l'image, et risque de tuer un processus de l'application.
- **Supprimer le pod à la coupure** : arrête tout, y compris l'application en production.

**Décidé par le propriétaire** (27 décembre 2026 : les cinq propositions sont retenues)

| Question | Réponse retenue |
|---|---|
| Un nouveau microservice, ou une extension du proxy SSH ? | nouveau service `kubernetes-proxy` |
| `kubectl` natif dès maintenant ? | non : le terminal web d'abord, `kubectl exec` par un ADR ultérieur |
| Épingler l'autorité du cluster et le nom, plutôt que le certificat ? | oui |
| Refuser un jeton qui peut plus que nécessaire ? | oui ; réponse incomplète du cluster : ouvrir et l'écrire à l'audit |
| Refuser par défaut les conteneurs qui touchent au nœud ? | oui, avec un réglage par compte sous un droit propre |

**Précisions apportées par la mise en œuvre de l'incrément (a)** (27 décembre 2026)

- **Livré** : un pod désigné par son nom, depuis le User Portal et l'Admin UI. Dans l'Admin UI, le terminal est un seul volet et ne sert que Kubernetes ; SSH reste dans le portail. Le terminal des deux consoles est désormais un paquet commun, `web/packages/terminal`.
- **Point 7, ce qui est contrôlé** : les droits du jeton dans l'espace du compte. Un droit donné dans un autre espace ne se voit pas, car Kubernetes répond pour un espace à la fois. Un cluster qui donne à tous des droits de plus fait refuser le jeton ; l'audit dit lequel.
- **Point 9** : la relecture vérifie aussi que le pod n'atteint pas le nœud.
- **Point 10, plus strict que prévu** : sont aussi refusés les capacités qui ouvrent le nœud, `procMount` autre que `Default`, les processus hôtes de Windows, et un conteneur dont les processus sont partagés avec un voisin privilégié. À l'inverse, un répertoire du nœud caché derrière un `PersistentVolume` ne se voit pas dans le pod.
- **Point 11** : une image sans shell est auditée comme ouverte, puis refusée : le cluster ne le dit qu'après l'ouverture.
- **Point 14** : le démarrage manqué du shell se reconnaît aux mots de `runc`. Avec un autre moteur, l'audit dit par prudence qu'un programme peut rester.
- **Un compte ne se déplace pas** : l'autorité, le nom du serveur et l'accès au nœud se règlent ; un autre pod, conteneur, shell ou jeton demande un autre compte.
- **Au Vault**, chaque réglage n'écrit que ses propres champs : deux administrateurs en même temps ne s'annulent pas.
- **Le jeton en mémoire** : son tampon est effacé une fois le shell ouvert, mais la bibliothèque HTTP en garde des copies que Go ne permet pas d'effacer.
- **Délais** : 15 s pour ouvrir côté proxy, 25 s côté navigateur.

**Précisions apportées par la mise en œuvre de l'incrément (b)** (29 décembre 2026)

- **Livré** : un compte désigne un pod par son nom, **ou** des pods par leurs étiquettes, jamais les deux. Dans le second cas, l'opérateur choisit à chaque ouverture, même quand un seul pod convient : le choix dit où il entre.
- **La sélection** : de 1 à 8 égalités `clé=valeur`, toutes exigées. Ni « différent de », ni « l'une de ces valeurs » : une sélection par exclusion prendrait des pods auxquels personne n'a pensé.
- **La liste** : la requête prévue au point 1, bornée à 100 pods en cours d'exécution. Le proxy vérifie lui-même les étiquettes. Il ne montre que les pods qu'il pourrait ouvrir : un pod qui atteint son nœud n'apparaît pas si le compte ne le permet pas. Au-delà de 100, l'écran dit que la liste est coupée.
- **Le choix** : un nom absent de la liste est refusé (`pod_not_chosen`), même si le jeton permettrait de l'ouvrir. L'identifiant du pod est retenu avec la liste : un homonyme recréé entre-temps est refusé, comme un pod qui a perdu son étiquette avant ou pendant l'ouverture.
- **Une minute pour choisir**, puis refus. Fermer l'onglet sans choisir ferme la connexion sans refus à l'audit. Le délai d'ouverture de 15 s repart après le choix.
- **Ce que voit l'opérateur** : les noms des pods, rien d'autre du cluster. L'audit d'ouverture écrit la sélection et le pod choisi.
- **Conséquence rappelée par l'écran d'administration** : le jeton ouvre alors tout le namespace. Et **qui peut étiqueter un pod peut l'ajouter à la liste**.

**Précisions apportées par la mise en œuvre de l'incrément (c)** (29 décembre 2026)

- **Livré** : la politique de commande d'ADR-0228 s'applique au shell d'un pod, `review` compris. Même écran, mêmes issues, même essai, mêmes approbateurs. L'ADR est mis en œuvre en entier.
- **Un seul code** : `pkg/cmdguard`, sorti du proxy SSH, est appelé par les deux proxies. Les règles n'ont pas changé.
- **Au point 12** : le Kubernetes Proxy gagne un interlocuteur, le Session Broker, pour demander une approbation (`SESSION_BROKER_URL`). Sans réponse, une ligne sous `review` est refusée ; le reste de la session continue.
- **Le changement de taille de la fenêtre** : le shell de busybox peut alors perdre la ligne en cours de frappe. Une fin de ligne permise pouvait donc s'exécuter seule. Le proxy retape la ligne entière avant l'Entrée quand la taille a changé pendant la frappe. Cela vaut aussi pour SSH.
- **Une ligne non validée est effacée** à la coupure, avant Ctrl-C et Ctrl-D.
- **Deux règles d'alerte de plus** (catalogue v4), pour les commandes signalées et refusées dans un pod.
