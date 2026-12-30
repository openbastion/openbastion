# Installation

**Kubernetes** : pas encore disponible. Aucun chart Helm n'est écrit ni publié ; [ADR-0241](../adr/0241-openbastion-s-installe-sur-kubernetes-par-un-chart-et-l-effet-de-chaque-panne-est-eprouve.md), accepté, en décrit la forme.

**Docker Compose (petit site on-premise, développement)** : `deploy/docker-compose/` (ADR-0033, mode d'emploi dans son `README.md`) — non recommandé pour un environnement de production au-delà d'un pilote. **C'est aujourd'hui le seul déploiement qui existe dans le dépôt**.

```sh
deploy/docker-compose/init.sh       # une fois : tire les secrets dans deploy/docker-compose/.env (0600) ; refuse d'écraser
# Idempotent : sur une installation antérieure à ADR-0215, ajoute les seuls secrets Redis manquants
deploy/docker-compose/init-redis.sh
# Mise à niveau d'une installation créée avant ADR-0203 : ajoute le secret DB propre à la Gateway.
deploy/docker-compose/init-api-gateway.sh
docker compose -f deploy/docker-compose/docker-compose.yml up -d --build --wait
echo "$MOT_DE_PASSE" | docker compose -f deploy/docker-compose/docker-compose.yml run --rm -T cli \
  user create -authn unix:///run/openbastion/authentication/internal.sock -username alice -roles platform-admin,vault-admin
```

**L'Admin UI** est servie par la Gateway sous `http://127.0.0.1:8080/ui/` (ADR-0036) : connexion locale ou fédérée, comptes privilégiés, création de politiques, demandes d'urgence à décider, sessions, relecture des enregistrements. Le jeton reste en mémoire : recharger la page déconnecte. Pour la connexion fédérée, déclarer chez le fournisseur l'URL de retour `https://<gateway>/ui/oidc/callback` (`OIDC_REDIRECT_URL`) ; pour l'offrir aussi dans le User Portal, déclarer en plus `https://<gateway>/portal/oidc/callback` et la renseigner dans `OIDC_PORTAL_REDIRECT_URL` (ADR-0169).

Ce que la pile garantit, et que `make test-compose` vérifie : mTLS entre tous les services ; une base et un rôle par service, aucun rôle n'ouvre la base d'un autre ; chaque service ne voit que son certificat et sa clé, **jamais la clé de l'autorité** (volume `pki-ca`, monté par le seul job `pki`) ; seuls l'API publique et le port SSH du proxy sont publiés, sur `127.0.0.1` (`OB_BIND` pour changer) ; aucun compte de démonstration ; aucun secret dans les journaux. **Le fichier `.env` est à sauvegarder hors de l'hôte** : ses clés rendent lisibles la chaîne d'audit, le Vault, les enregistrements et les rattachements Redis encore vivants. Le Redis Compose est éphémère et n'est pas sauvegardé ; après redémarrage/restauration, les navigateurs doivent créer un nouvel attachement. Les certificats des services sont renouvelés à chaque `up` (720 h par défaut, `OB_CERT_TTL`).
