# Kubernetes Proxy

Le seul service qui parle à un cluster Kubernetes (ADR-0238). Il ouvre un shell enregistré dans un conteneur qui existe, depuis le terminal web des deux consoles, et rien d'autre : ni `kubectl`, ni redirection de port, ni copie de fichiers.

```text
navigateur ──► Gateway ──► Kubernetes Proxy ──► API du cluster (autorité et nom épinglés)
                               ├──► Password Vault    octroi à usage unique : cluster, pod, conteneur, shell, jeton
                               ├──► Command Recorder  chaque ligne avant son Entrée
                               ├──► Session Broker    approbation d'une ligne sous `review`
                               └──► Audit Service     ouverture, refus, coupure, programme qui peut rester
```

## Ce qu'il garantit

- **Quatre requêtes au cluster**, écrites dans le code : les droits du jeton, la lecture du pod, la liste des pods d'une sélection, `exec`.
- **Rien ne vient du navigateur** sauf la frappe, la taille de l'écran et le choix d'un pod dans la liste montrée : le reste vient du Vault.
- **Le jeton ne part qu'au cluster épinglé** : autorité, nom et usage « serveur » vérifiés, TLS 1.2 au moins, aucune redirection suivie.
- **Un jeton qui peut plus qu'ouvrir un shell est refusé**, dans l'espace du compte.
- **Le pod ouvert est celui qui a été vérifié** : relu après l'ouverture, avant la première touche.
- **Un pod hors de la liste ne s'ouvre pas**, même nommé à la main dans la requête ; ni un homonyme, ni un pod qui a perdu ses étiquettes.
- **Un conteneur qui atteint son nœud est refusé**, sauf réglage du compte.
- **Enregistrer, puis transmettre** : sans acquittement du Command Recorder, la ligne ne part pas et la session se termine.
- **La politique de commande du compte** (ADR-0228, `pkg/cmdguard`) est appliquée après l'enregistrement et avant l'Entrée ; le proxy qui ne peut pas l'appliquer n'ouvre rien.
- **À la coupure**, plus rien ne passe ; le shell reçoit Ctrl-C puis Ctrl-D. S'il ne dit pas sa fin en 2 s, l'audit écrit `session.process_may_remain`.

## Les paquets

| Paquet | Rôle |
|---|---|
| `cmd/kubernetes-proxy` | configuration et démarrage |
| `internal/interfaces` | établissement et révocation d'une session, terminal |
| `internal/cluster` | les quatre requêtes, le jugement des droits et du pod, le protocole d'`exec` ; `clustertest` est un faux cluster pour les tests |
| `internal/domain` | tickets à usage unique |
| `internal/infrastructure` | clients mTLS de l'Audit et des autres services |

La cible d'un compte est décrite dans `pkg/kubetarget`, partagé avec le Vault.

## Réglages

Éteint tant que `KUBERNETES_ENABLED` ne vaut pas `true`. Sous mTLS, il écoute sur sa socket, ou sur le port que `PORT` donne (8093 d'habitude), à ne jamais publier. Les variables sont dans [la configuration](../../../docs/deployment/configuration.md) ; le rôle à créer dans le cluster, dans [les comptes privilégiés](../../../docs/administration/privileged-accounts.md).

## Tests

```sh
go test ./services/proxy/kubernetes-proxy/...
make fuzz FUZZ_PACKAGES=./services/proxy/kubernetes-proxy/internal/cluster
go test ./test/integration -run '^TestKubernetes' -v    # vrai k3s, processus réels, mTLS, navigateur
```

Le dernier demande Docker et l'image de k3s, que `scripts/ci/fetch-kubernetes-test-images.sh` télécharge ; le parcours du navigateur demande aussi `make ui-build`. Sans eux les tests se sautent, sauf avec `OPENBASTION_KUBERNETES_REQUIRED=1`.
