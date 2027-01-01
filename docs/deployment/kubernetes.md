# Installer et exploiter OpenBastion sur Kubernetes

**Public** équipes exploitation. Le chart est `deploy/helm/openbastion` ; les décisions sont dans [ADR-0241](../adr/0241-openbastion-s-installe-sur-kubernetes-par-un-chart-et-l-effet-de-chaque-panne-est-eprouve.md). Éprouvé à chaque changement sur **k3s** seulement, à un puis trois nœuds. OpenShift n'est pas revendiqué.

Une installation sert **un seul client** ([ADR-0239](several-clients.md)) et occupe seule son espace de noms.

## 1. Ce que vous apportez

Le chart n'installe que les services d'OpenBastion. Il vous revient de fournir, et de rendre hautement disponibles si vous en avez besoin :

| Élément | Exigence |
|---|---|
| Cluster | Kubernetes 1.30 ou plus, au moins **deux nœuds** pour les services et un réseau qui applique les `NetworkPolicy` (§5) |
| Version de k3s | **1.34.13 est la version éprouvée. N'utilisez pas la 1.34.2** : sous charge, elle peut continuer à donner aux pods d'anciens `Secret`, sans jamais se rétablir. Un secret remplacé n'est alors pas repris. Pour comparer : `kubectl get --raw '/api/v1/secrets?limit=1'` et `'/api/v1/secrets?resourceVersion=0&limit=1'` doivent donner des `resourceVersion` proches |
| **DNS du cluster** | **Au moins deux instances, sur des nœuds différents.** Avec une seule, la perte de son nœud arrête toute l'installation, même les services en deux exemplaires. k3s n'en a qu'une par défaut : `kubectl -n kube-system scale deployment/coredns --replicas=2` |
| PostgreSQL 16 | Une base et un rôle par service, en TLS vérifié. `deploy/docker-compose/postgres-init.sh` montre lesquels |
| Stockage pour l'Audit | Un volume **attachable à un autre nœud**. Avec un disque local, l'Audit Service ne repart pas ailleurs si son nœud est perdu. Préférez une classe de stockage en `volumeBindingMode: WaitForFirstConsumer` : en `Immediate`, sur k3s 1.34.13, environ un pod sur cent reste `Pending` cinq minutes alors que son volume est prêt (4 sur 381 essais, contre 0 sur 600), puis repart seul. Avec `helm --wait`, laissez donc au moins `--timeout 10m` |
| Redis | Pour le terminal, les écrans, les ateliers, l'observation et la prise en main dans le navigateur. TLS 1.3 avec certificat client ; droits dans `deploy/docker-compose/redis-acl.sh` |
| Stockage objet S3 | Pour les écrans : verrou d'objet et rétention posés avant (`recording-provisioner`) |
| Transit | Recommandé pour les clés maîtresses ([rotation des clés](../security/key-management.md)) |
| Entrée | Votre contrôleur d'entrée, qui joint la Gateway **en HTTPS** et accepte les WebSocket |
| Helm | 4.3.3 est la version éprouvée |

## 2. L'image

Rien n'est publié : construisez l'image et poussez-la dans votre registre.

```sh
docker build -f deploy/docker-compose/Dockerfile --target runtime -t registry.example.com/openbastion:0.0.1 .
docker push registry.example.com/openbastion:0.0.1    # affiche l'empreinte sha256:… à mettre dans image.digest
```

Le terminal, l'explorateur de fichiers et la prise en main dans le navigateur se choisissent **aussi** à la construction : `--build-arg VITE_OPENBASTION_WEB_TERMINAL=true`, `VITE_OPENBASTION_WEB_SFTP=true`, `VITE_SESSION_TAKEOVER_ENABLED=true`. Le chart n'accepte qu'une empreinte, jamais une étiquette seule.

## 3. L'espace de noms, les certificats et les secrets

```sh
kubectl create namespace acme
kubectl label namespace acme pod-security.kubernetes.io/enforce=restricted
```

**Les certificats internes.** Chaque service a son identité. Deux façons :

- `certificates.source: secrets` (défaut) : vous créez `openbastion-<service>-tls` avec `tls.crt`, `tls.key` et `ca.crt`. L'identité est `spiffe://<trustDomain>/<service>` ; les noms DNS sont `<service>` et `localhost`, plus `*.<service>` pour un proxy ; l'adresse est `127.0.0.1`. Il en faut un aussi pour `admin-cli`, et pour `target-discovery` si vous l'activez (§9).
- `cert-manager` : le chart demande ces mêmes certificats à l'autorité que vous nommez. Elle ne doit signer que pour cette installation.

Un certificat renouvelé est repris sans redémarrage.

**Les secrets.** Le chart n'en crée aucun et refuse un secret écrit dans les valeurs. Vous créez un `Secret` `openbastion-<service>` par service, dont les clés portent le nom des variables :

| `Secret` | Clés obligatoires |
|---|---|
| `openbastion-authentication` | `DATABASE_URL`, `TOKEN_SIGNING_KEY_HEX` |
| `openbastion-authorization`, `-workflow-service`, `-api-gateway` | `DATABASE_URL` |
| `openbastion-session-broker` | `DATABASE_URL`, `SESSION_METADATA_HMAC_KEY_FILE` |
| `openbastion-password-vault`, `-command-recorder` | `DATABASE_URL`, puis Transit ou `KMS_KEY_HEX` |
| `openbastion-audit-service` | `DATABASE_URL`, `AUDIT_CHAIN_KEY_HEX` |
| `openbastion-video-recorder` (écrans) | `DATABASE_URL`, `S3_ACCESS_KEY`, `S3_SECRET_KEY`, puis Transit ou `VIDEO_RECORDER_KMS_KEY_HEX` |
| `openbastion-api-gateway`, avec Redis | par fonction activée : `SSH_TERMINAL_`, `SCREEN_ATTACH_`, `SHADOW_ATTACH_` ou `TAKEOVER_ATTACH_`, suivi de `REDIS_PASSWORD` et `REDIS_ENCRYPTION_KEY` |

`DATABASE_URL` se termine par `?sslmode=verify-full&sslrootcert=/postgres/ca.crt`. Les autres clés possibles sont dans `deploy/helm/openbastion/services.yaml` ; nommez celles que vous ajoutez dans `services.<service>.optionalSecretKeys`. **Conservez ces secrets hors du cluster** : sans la clé du Vault ou celle de l'Audit, une base restaurée ne se relit pas.

Restent un `Secret` `kubernetes.io/tls` pour la Gateway, et une `ConfigMap` avec `ca.crt`, l'autorité de votre PostgreSQL.

## 4. Installer

Partez de `values.yaml`, où chaque valeur est expliquée. Une valeur obligatoire absente arrête l'installation, et le message dit laquelle.

```sh
helm install openbastion deploy/helm/openbastion -n acme -f acme.yaml --wait --timeout 10m
printf '%s\n' "$MOT_DE_PASSE" | deploy/helm/admin-cli.sh acme user create -username alice -roles platform-admin,vault-admin
deploy/helm/admin-cli.sh acme audit verify-chain </dev/null
```

**Un pod peut redémarrer une ou deux fois au tout début**, quand le cluster n'a pas encore appliqué ses règles réseau : sa première connexion est refusée et il recommence.

**Clients SSH et clients de base de données.** Chaque instance de proxy a sa propre adresse : un ticket est lié à une instance. Avec deux instances, `proxies.ssh.publicEndpoint: "ssh-{index}.bastion.example.com:2222"` demande deux noms, `ssh-0…` et `ssh-1…`, chacun vers le service `ssh-proxy-public-<index>`. N'ajoutez jamais un répartiteur commun devant.

### Avec Traefik, sur k3s

La Gateway est l'API d'OpenBastion, pas un contrôleur d'entrée : elle se place derrière le vôtre. Avec le Traefik livré par k3s, partez de deux fichiers, éprouvés tels quels en CI :

- `deploy/helm/examples/traefik-values.yaml`, à fusionner dans vos valeurs : la Gateway n'accepte que Traefik, et croit de lui l'adresse du client ;
- `deploy/helm/examples/traefik.yaml` : la route, la vérification du certificat de la Gateway, et l'adresse réelle des clients. Changez-y l'espace de noms et le nom `bastion.example.com`.

```sh
kubectl -n acme create secret tls bastion-tls --cert=bastion.crt --key=bastion.key
kubectl -n acme create configmap gateway-ca --from-file=ca.crt    # si votre propre autorité a signé ce certificat
kubectl apply -f traefik.yaml
helm install openbastion deploy/helm/openbastion -n acme -f acme.yaml -f traefik-values.yaml --wait --timeout 10m
```

Ne retirez pas `externalTrafficPolicy: Local` : sans lui, tous vos utilisateurs ont la même adresse et partagent un seul budget de connexions. Avec plusieurs nœuds, faites alors pointer le nom vers ceux qui portent Traefik. Les sessions SSH et les clients natifs ne passent pas par Traefik.

## 5. Vérifier les règles réseau

Le chart ferme l'espace de noms et n'ouvre que les flux nécessaires. **Il ne peut pas vérifier que votre cluster applique ces règles** ; certains réseaux les ignorent en silence. Faites l'essai, depuis un autre espace de noms :

```sh
kubectl run essai --rm -i --restart=Never --image=busybox:1.36 -- nc -zv -w 5 password-vault.acme.svc 8081
```

La commande doit **échouer** par dépassement de délai. Si elle réussit, vos règles ne sont pas appliquées : changez de réseau avant de mettre l'installation en service.

## 6. Mettre à jour

```sh
helm upgrade openbastion deploy/helm/openbastion -n acme -f acme.yaml --wait --timeout 30m
```

Sauvegardez d'abord ([mises à jour](upgrades.md)). Un proxy qui part refuse les nouvelles sessions et laisse finir les ouvertes pendant `proxies.drainSeconds`, 300 par défaut. Prévoyez ce temps **par instance** dans `--timeout`. Pendant ce délai, une nouvelle session attribuée à ce proxy est refusée ; redemandez-en une. Un shell ou un écran resté ouvert au-delà est coupé, et le motif est dit à la personne.

**Faites-la à une heure calme.** Elle redémarre aussi l'Audit Service, qui est seul. Une commande tapée dans un shell ou une requête vers une base de données attend son retour, 30 secondes au plus, puis s'exécute (ADR-0245) : 8,7 secondes au plus dans l'essai. Un transfert de fichiers coupe encore sa session. Une session au repos continue.

## 7. Ce que fait chaque panne

Mesuré le 30 décembre 2026 sur un k3s à trois nœuds, tous sur une même machine à 4 cœurs, deux exemplaires de chaque service. Un passage : ce sont des ordres de grandeur, pas des engagements. Une session était demandée toutes les 100 ms environ. Chaque panne est rejouée en CI, qui affiche ses propres durées.

| Panne | Sessions ouvertes | Nouvelles sessions |
|---|---|---|
| Un exemplaire de `api-gateway` s'arrête net | Celles du navigateur qu'il relayait se ferment ; les autres continuent | Refusées 0,3 s au plus |
| … de `authentication`, `authorization`, `session-broker`, `password-vault`, `command-recorder` | Continuent | Refusées 0,2 à 0,5 s au plus |
| … d'un proxy SSH | **Les siennes sont coupées**, celles de l'autre continuent | Refusées 0,6 s ; les terminaisons de la famille reviennent en 0,8 s. Une session confiée à l'instance qui redémarre n'ouvre son port qu'après 3 à 7 s : le client `ssh` réessaie |
| `audit-service` s'arrête net | Continuent **au repos** ; une commande de shell attend son retour, 5,7 s mesurées le 31 décembre 2026, une requête de base et un transfert de fichiers aussi (ADR-0245, ADR-0246) | Refusées 6,8 s |
| PostgreSQL absent | Non rejoué : une commande que personne n'enregistre n'est pas exécutée (ADR-0008) | Refusées jusqu'à son retour, plus 0,7 s |
| Redis absent | Non rejoué : les terminaux du navigateur se ferment (ADR-0215) | SSH natif s'ouvre ; écrans et ateliers refusés jusqu'à son retour, plus 0,8 s |
| Stockage objet absent | Non rejoué : un écran qui ne s'enregistre plus est coupé | SSH s'ouvre ; écrans refusés jusqu'à son retour, plus 29,6 s, dues surtout au redémarrage du SeaweedFS de l'essai |
| Mise à jour de tous les services | **Continuent** pendant `drainSeconds` ; une commande de shell attend le retour de l'Audit Service, 8,7 s au plus (12 sessions, une commande chaque seconde), une requête de base aussi ; un transfert de fichiers également, 9,1 s au plus (4 clients SFTP, 273 fichiers, aucun coupé) | Trou le plus long : 8,6 s, avec 45 s d'attente (31 décembre 2026) |
| Un nœud vidé (`kubectl drain`) qui portait l'Audit Service | Même arrêt progressif, non rejoué avec des sessions ouvertes | Trou le plus long : 5,9 s |
| Un nœud perdu, sans l'Audit Service | Celles du nœud sont perdues ; ailleurs, elles continuent | S'ouvrent après 57 s (mesuré sur un site isolé, §11), **sauf celles confiées au proxy de ce nœud**, refusées jusqu'à ce qu'une personne agisse (§8) |
| Un nœud perdu, avec l'Audit Service | Celles du nœud sont perdues ; ailleurs, elles continuent au repos | **Aucune, jusqu'à ce qu'une personne agisse** (§8) |

Pour le nœud perdu : ce qui est en deux exemplaires répond de nouveau après 51 s, le temps que le cluster constate la perte. Une fois le nœud marqué, les sessions s'ouvrent après 12,7 s.

## 8. Un nœud est perdu

**Kubernetes ne remplace pas seul un proxy ni l'Audit Service d'un nœud muet, et c'est voulu.** Le nœud tourne peut-être encore, coupé du réseau, avec des sessions ouvertes et le disque de l'Audit. Tant que personne n'a tranché, aucune nouvelle session ne s'ouvre s'il portait l'Audit Service, celles confiées à son proxy sont refusées sinon, et une terminaison de la famille concernée répond `503`.

1. **Repérez** le nœud : `kubectl get nodes` le dit `NotReady`, et `kubectl -n acme get pods -o wide` montre ce qu'il portait.
2. **Vérifiez qu'il est arrêté.** Éteignez-le depuis l'hyperviseur, la console du fournisseur ou l'alimentation, et constatez-le là. Un `ping` sans réponse ne prouve rien.
3. **Dites-le au cluster**, seulement après :
   ```sh
   kubectl taint node NOEUD node.kubernetes.io/out-of-service=nodeshutdown:NoExecute
   ```
   Les pods repartent sur un autre nœud et le volume de l'Audit s'y attache.
4. **Contrôlez** : `deploy/helm/admin-cli.sh acme audit verify-chain </dev/null`, puis ouvrez une session.
5. **Au retour du nœud**, retirez la marque : `kubectl taint node NOEUD node.kubernetes.io/out-of-service-`.

**Ne marquez jamais un nœud qui tourne encore.** Un proxy isolé pourrait relayer une session que le bastion croit terminée, et deux Audit Services se partageraient les mêmes fichiers.

Pour une maintenance prévue, utilisez `kubectl drain NOEUD --ignore-daemonsets --delete-emptydir-data` : les proxys laissent finir leurs sessions, et l'Audit Service s'arrête le temps de changer de nœud.

## 9. Déclarer les cibles depuis Kubernetes

Une équipe écrit un objet `OpenBastionTarget` dans son espace de noms ; un administrateur d'OpenBastion [l'adopte](../administration/privileged-accounts.md#adopter-une-cible-déclarée-dans-kubernetes-adr-0242). **La déclaration seule n'ouvre rien.** Éteint par défaut ([ADR-0242](../adr/0242-une-cible-se-declare-dans-kubernetes-et-un-administrateur-l-adopte.md)).

1. **Créez le type**, une fois par cluster, avec les droits d'administrateur du cluster : `kubectl apply -f deploy/helm/openbastiontarget.yaml`. Helm ne l'installe pas et ne le met pas à jour : réappliquez-le quand il change. Le supprimer supprime toutes les déclarations du cluster.
2. **Créez le certificat** `openbastion-target-discovery-tls`, comme les autres (§3). Avec cert-manager, rien à faire.
3. **Nommez les espaces**, dans vos valeurs :
   ```yaml
   targetDiscovery:
     enabled: true
     namespaces: [shop, billing]
     # Pour les shells dans des pods déclarés seulement ; demande proxies.kubernetes :
     cluster: {address: "k8s.example.com:6443", serverName: k8s.example.com, caConfigMap: kube-root-ca.crt}
   networkPolicies:
     kubernetesApi: {to: [{ipBlock: {cidr: 192.0.2.10/32}}], port: 6443}
   ```
   `cluster.address` est l'adresse par laquelle le Kubernetes Proxy joint l'API : elle doit être dans `network.targetCIDRs`, hors de `clusterCIDRs`. Pour `kubernetesApi`, l'adresse à mettre est celle que montre `kubectl -n default get endpointslices`, pas celle du service `kubernetes`.
4. **Donnez aux équipes le droit de déclarer.** Aucun rôle du cluster ne l'a, `edit` compris. `deploy/helm/examples/openbastiontargets.yaml` contient ce droit et un exemple de chaque forme de déclaration.

`target-discovery` est le seul pod qui reçoit un jeton du cluster. Il peut **lister les `OpenBastionTarget` des espaces nommés**, et rien d'autre : ni pod, ni secret, ni autre espace. Le chart crée ce droit dans chaque espace. Si vous ne pouvez pas y écrire, mettez `createRoles: false` et remettez au responsable de l'espace le `Role` et le `RoleBinding` que `helm template` affiche avec `true`.

**Si le cluster ne répond plus**, rien ne disparaît : l'onglet garde le dernier état connu et le dit. Une déclaration retirée ne ferme pas le compte adopté ; elle est signalée.

### Ouvrir un service du cluster

Les adresses du cluster (`network.clusterCIDRs`) ne sont jamais des cibles, sauf les services que vous nommez un par un :

```yaml
network:
  clusterServices:
    - {namespace: shop, name: db, port: 5432, clusterIP: 10.43.7.9, podLabels: {app: db}}
```

- `clusterIP` est l'adresse que montre `kubectl -n shop get service db`. **Si le service est recréé avec une autre adresse, plus aucune session ne s'y ouvre** jusqu'à ce que vous la corrigiez : l'équipe choisit ce que répond le nom, pas vous. Fixez `spec.clusterIP` dans le service pour l'éviter. Un service sans adresse propre (`clusterIP: None`) ne peut pas être ouvert.
- `podLabels`, et `podPort` s'il diffère de `port`, désignent ses pods dans les règles réseau.
- L'équipe le déclare par `service: {name: db, port: 5432}`, dans son propre espace. Un compte créé à la main utilise `db.shop.svc.cluster.local:5432`.
- L'espace de noms d'OpenBastion et l'API du cluster ne peuvent pas être ouverts.

## 10. Brancher vos fournisseurs d'identité

OIDC, annuaires, SAML et SCIM se déclarent dans le fichier `IDENTITY_PROVIDERS_FILE`, décrit dans [`identity-providers.md`](../administration/identity-providers.md#plusieurs-fournisseurs-à-la-fois-adr-0076). Ce fichier en nomme d'autres. Dans le cluster, ils ont deux emplacements :

| Fichier | Où vous le mettez | Chemin à écrire dans le JSON |
|---|---|---|
| Public : certificat SAML, table des rôles, autorité d'un annuaire | une `ConfigMap` | `/files/<nom>` |
| Secret : `client_secret_file`, `bind_password_file` | le `Secret` `openbastion-authentication` | `/keys/<nom>` |

Un nom de fichier est en minuscules, avec chiffres, `.`, `-` et `_`.

1. **Écrivez `providers.json`**, par exemple pour un fournisseur SAML qui annonce ses départs par SCIM et un annuaire :
   ```json
   {"saml": [{"id": "corp", "label": "Connexion Corp", "entity_id": "https://idp.example/realms/corp",
     "sso_url": "https://idp.example/realms/corp/protocol/saml", "certificate_file": "/files/corp-saml.pem",
     "sp_entity_id": "https://bastion.example.com", "acs_url": "https://bastion.example.com/auth/saml/corp/acs",
     "groups_attribute": "groups", "role_map_file": "/files/corp-roles.json", "scim": {}}],
    "directories": [{"id": "labs", "label": "Laboratoires", "url": "ldaps://ldap.labs.example:636", "ca_file": "/files/labs-ca.pem",
     "schema": "rfc", "bind_dn": "cn=svc,dc=labs", "bind_password_file": "/keys/labs-bind-password",
     "user_base_dn": "ou=people,dc=labs", "group_base_dn": "ou=groups,dc=labs", "role_map_file": "/files/labs-roles.json"}]}
   ```
2. **Créez la `ConfigMap`**, où ce fichier porte le nom de la variable :
   ```sh
   kubectl -n acme create configmap identity-providers --from-file=IDENTITY_PROVIDERS_FILE=providers.json \
     --from-file=corp-saml.pem --from-file=corp-roles.json --from-file=labs-ca.pem --from-file=labs-roles.json
   ```
3. **Ajoutez les secrets** au `Secret` `openbastion-authentication`, sous le nom écrit dans le JSON : ici `labs-bind-password`.
4. **Nommez-les dans vos valeurs**, puis mettez à jour (§6) :
   ```yaml
   services:
     authentication:
       configMap: identity-providers
       files: [IDENTITY_PROVIDERS_FILE]
       identityProviders:
         files: [corp-saml.pem, corp-roles.json, labs-ca.pem, labs-roles.json]
         secrets: [labs-bind-password]
   ```
5. **Ouvrez le réseau, pour OIDC et les annuaires seulement** : l'Authentication Service les appelle, et `networkPolicies.extraEgress.authentication` doit nommer leur adresse. SAML n'en demande pas, c'est le navigateur qui y va.
6. **Pour SCIM**, c'est le fournisseur qui appelle : votre contrôleur d'entrée doit laisser passer `/scim/v2`. Créez le secret :
   ```sh
   deploy/helm/admin-cli.sh acme scim create-token -provider corp -days 365 </dev/null
   ```

**Après un changement dans la `ConfigMap` ou le `Secret`**, y compris un certificat SAML renouvelé, redémarrez : `kubectl -n acme rollout restart deployment/authentication`. Le chart ne lit pas leur contenu et ne le fait pas seul.

**Une erreur n'arrête pas ce qui tourne.** Le nouveau pod ne démarre pas, l'ancien continue de servir. Un nom absent de la `ConfigMap` ou du `Secret` se lit dans `kubectl -n acme get events` ; un fichier refusé, dans `kubectl -n acme logs -l app.kubernetes.io/component=authentication --prefix --tail=20`, avec l'entrée et le champ. Corrigez avant tout redémarrage de nœud : l'ancien pod ne serait pas remplacé.

## 11. Sites isolés

Pour des cibles que le cluster ne joint pas (ADR-0250). Un agent installé dans chaque site vient à **Agent Control**, le seul service exposé avec la Gateway.

1. **Une base de plus** : rôle et base `agent_control`, comme pour les autres services.
2. **Un certificat et un secret de plus** : `openbastion-agent-control-tls` au nom de `agent-control`, sauf avec cert-manager, et `openbastion-agent-control` avec `DATABASE_URL`.
3. Dans vos valeurs :

   ```yaml
   remoteSites:
     enabled: true
     publicEndpoint: agents.example.com:443     # ce que les agents appellent ; changé, chacun est à réenrôler
     service: {type: LoadBalancer, port: 443}
   networkPolicies:
     agentClients: [{ipBlock: {cidr: 203.0.113.0/24}}]   # les adresses publiques de vos sites
   ```
4. `helm upgrade`, faites pointer le nom vers le service `agent-control-public`, puis suivez [le guide des sites](../administration/remote-sites.md).

**Une seule adresse pour toutes les instances**, à l'inverse des proxies : l'agent ouvre des connexions jusqu'à être sur chacune. Le répartiteur ne doit ni terminer le TLS, ni toujours envoyer un même agent à la même instance.

**Avec Traefik**, sur le port 443 qu'il a déjà, ajoutez `deploy/helm/examples/traefik-agents-values.yaml` à vos valeurs et appliquez `traefik-agents.yaml`, éprouvés tels quels en CI. Traefik lit le nom demandé et passe la connexion sans l'ouvrir. Agent Control voit alors tous les sites sous l'adresse de Traefik : ils partagent la borne de 64 connexions pas encore reconnues.

**Ce que fait chaque panne** d'un site à deux agents, mesuré le 1ᵉʳ janvier 2027 sur un k3s à trois nœuds, tous sur une même machine à 4 cœurs, deux instances d'Agent Control, dix sessions ouvertes. Un ou deux passages : des ordres de grandeur, pas des engagements. Chaque panne est rejouée en CI.

| Panne | Sessions ouvertes vers le site | Nouvelles sessions |
|---|---|---|
| Une instance d'`agent-control` s'arrête net | **Les siennes se ferment** en 0,1 s, les autres continuent : 3 sur 10 dans l'essai, la répartition n'est pas égale | Trou le plus long : 1,3 s. Les agents sont de nouveau sur les deux instances en 6 à 8 s |
| Un agent s'arrête net | **Les siennes se ferment** en 0,3 s, celles de l'autre continuent (5 sur 10) | Trou le plus long : 2,7 s, sans refus |
| Mise à jour d'`agent-control` | **Continuent** pendant `proxies.drainSeconds` (10 sur 10, 30 s d'essai) | Trou le plus long : 3 s, sans refus |
| Un nœud perdu, autre que celui de l'Audit Service | Celles qui passent par lui, par son proxy SSH ou par son `agent-control`, sont perdues : **une sur quatre reste en moyenne** (14 sur 40 dans un essai), et peut-être aucune si elles sont peu nombreuses, car Kubernetes tire l'`agent-control` de chacune au sort | S'ouvrent de nouveau après 57 s. **Une session confiée au proxy SSH de ce nœud reste refusée** jusqu'à ce qu'il soit marqué (§8), site isolé ou non ; ensuite, 15 de suite s'ouvrent en 42 s |

## 12. Hôtes surveillés

Pour savoir qui entre sur vos serveurs sans passer par OpenBastion (ADR-0251). Un Security Agent installé sur chacun le dit à **Host Telemetry**.

1. **Une base de plus** : rôle et base `host_telemetry`, comme pour les autres services.
2. **Un certificat et un secret de plus** : `openbastion-host-telemetry-tls` au nom de `host-telemetry`, sauf avec cert-manager, et `openbastion-host-telemetry` avec `DATABASE_URL`.
3. Dans vos valeurs :

   ```yaml
   monitoredHosts:
     enabled: true
     publicEndpoint: hosts.example.com:443      # ce que les agents appellent ; changé, chacun est à réenrôler
     bastionAddresses: [10.0.0.0/24]            # d'où OpenBastion arrive sur vos cibles : souvent les nœuds
     service: {type: LoadBalancer, port: 443}
   networkPolicies:
     hostClients: [{ipBlock: {cidr: 10.0.0.0/8}}]   # les adresses de ces hôtes
   ```
4. `helm upgrade`, faites pointer le nom vers le service `host-telemetry-public`, puis suivez [le guide des hôtes](../administration/host-monitoring.md).

**Sans `bastionAddresses`, toute session sans certificat éphémère alerte à tort** : `helm` le rappelle à l'installation. Le répartiteur ne doit pas terminer le TLS.

**Avec Traefik**, sur le port 443 qu'il a déjà, ajoutez `deploy/helm/examples/traefik-hosts-values.yaml` à vos valeurs et appliquez `traefik-hosts.yaml`, éprouvés tels quels en CI.

**Une panne de Host Telemetry ne touche aucune session, et ne perd rien** : les agents gardent ce qui n'est pas reçu et le renvoient. Mesuré le 1ᵉʳ janvier 2027 sur un k3s à trois nœuds, tous sur une même machine à 4 cœurs, deux instances, vingt hôtes qui envoient cinq connexions par seconde. Un passage : des ordres de grandeur. Les 4 931 connexions envoyées pendant ces pannes sont là, une fois chacune. Rejoué en CI.

| Panne | Plus long silence d'un hôte |
|---|---|
| Une instance s'arrête net | 2,2 s |
| Plus aucune instance pendant 12 s | 19 s. 25 sessions de suite s'ouvrent pendant ce temps ; la lecture répond `502` |
| Mise à jour | 1,2 s |
| PostgreSQL arrêté net, relancé 10 s après | 14 s |
| Un nœud perdu | 2,2 s, avec un répartiteur qui essaie le nœud suivant au bout d'une seconde. Comptez le délai du vôtre |

## 13. Limites

- **L'Audit Service est un point unique** : pendant son absence, aucune session ne s'ouvre. Une commande de shell, une requête de base ou un transfert de fichiers attend 30 secondes, puis sa session est coupée.
- **Un nœud perdu peut couper une session d'un autre nœud.** Si une commande y est validée avant que le cluster ait retiré le nœud perdu, et que le Command Recorder joint était dessus, la commande n'est pas exécutée et la session est coupée. Une session laissée au repos continue.
- **Un proxy absent bloque les terminaisons de sa famille.**
- **La clé d'hôte du proxy SSH est tirée à chaque démarrage** : après un redémarrage, un client `ssh` signale une clé changée.
- **Les limites de débit de la Gateway sont par instance** : deux Gateways, deux fois le budget.
- **Une adresse de service libérée puis reprise par un autre espace n'est pas vue** si le nom ouvert répond toujours cette adresse. L'identité épinglée du compte l'est.
- Qui administre le cluster lit ses `Secret` : il est dans le périmètre de confiance.
- Non éprouvés ici : la perte de Transit, un contrôleur d'entrée autre que le Traefik de k3s, un vrai cert-manager, un réseau autre que celui de k3s, la haute disponibilité de vos dépendances, l'arrêt progressif d'une session RDP.
