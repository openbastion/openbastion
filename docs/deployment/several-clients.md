# Servir plusieurs clients

Un client, une installation (ADR-0239). Chacun a ses services, sa base, ses clés et son autorité. Le [modèle de menace](../security/threat-model-installation-isolation.md) dit ce que cela protège, et ce qui reste à votre charge.

## Créer l'installation d'un client

```sh
cd deploy/docker-compose
mkdir -m 700 -p /etc/openbastion
./init.sh --name acme --gateway-port 8081 --ssh-port 2223 /etc/openbastion/acme.env
docker compose -f docker-compose.yml --env-file /etc/openbastion/acme.env up -d --build --wait
```

Le nom compte 1 à 40 minuscules, chiffres et tirets. Le fichier écrit porte `INSTALLATION_NAME`, `COMPOSE_PROJECT_NAME`, `OB_TRUST_DOMAIN`, les deux ports, et des secrets neufs. **Passez toujours `--env-file`** : sans lui, Compose agit sur l'installation par défaut.

Donnez à chaque client **son propre nom d'hôte public** dans le reverse proxy, jamais le même nom à deux ports : un navigateur enverrait à l'un les cookies de l'autre.

## Vérifier que rien n'est partagé

```sh
./check-installations.sh /etc/openbastion/acme.env /etc/openbastion/globex.env
```

Le code de sortie est 0 si aucun secret, nom, domaine de confiance, port, domaine WebAuthn ou clé Transit n'est commun. Sinon, chaque variable en cause est nommée, sans sa valeur. Lancez-le à chaque nouveau client et après chaque changement de ces fichiers. Il lit des fichiers : un conteneur pas encore recréé peut tourner avec d'anciennes valeurs.

## Donner un nom à une installation existante

Ajoutez à son fichier :

```sh
INSTALLATION_NAME=acme
COMPOSE_PROJECT_NAME=openbastion     # celui d'aujourd'hui : un autre créerait des volumes vides
OB_TRUST_DOMAIN=acme.openbastion.local
OB_GATEWAY_PORT=8080                 # ceux d'aujourd'hui
OB_SSH_PORT=2222
```

Puis relancez `docker compose … up -d`. Tous les services redémarrent ensemble : les certificats sont réémis sous le nouveau domaine, et chaque base reçoit le nom. Les sessions ouvertes sont coupées.

**Sans Docker Compose**, donnez la même `INSTALLATION_NAME` à tous les services qui ont une base, et un `TLS_TRUST_DOMAIN` propre à tous les services ([certificats](tls-certificates.md)).

## Un service refuse de démarrer

`this database belongs to another installation: it is "acme", and INSTALLATION_NAME is "globex"` : le service est pointé sur la base d'un autre client. Rien n'y a été lu ni écrit. Corrigez `DATABASE_URL`.

Si c'est bien la bonne base et que l'installation change réellement de nom, arrêtez ses services puis, dans **chacune** de ses bases, avec le rôle propriétaire :

```sql
UPDATE openbastion_installation SET name = 'nouveau-nom', named_at = now();
```

Une base restaurée garde le nom de l'installation d'origine : la reprise se fait sous ce nom.

## Mettre à jour

Les images portent la même étiquette pour tous les clients d'une machine. Après une reconstruction, chaque installation prend la nouvelle version à son prochain `up`. Mettez-les à jour l'une après l'autre, avec la [procédure habituelle](upgrades.md).
