# Envoyer le journal d'audit à un SIEM

Mettre en place l'export d'ADR-0227 de bout en bout : un collecteur, l'Audit Service, puis les règles du SIEM. Le format des lignes, les variables et les pannes sont dans [`audit-and-compliance.md`](audit-and-compliance.md).

```mermaid
flowchart LR
    A[Audit Service] -->|HTTPS, certificat client| V[Vector]
    V -->|fichier du jour| F[(Lignes gardées)]
    V -.->|à ajouter| S[SIEM]
```

**Mettez le collecteur sur une autre machine** que l'Audit Service : ce qui est déjà parti est alors hors de portée de qui tient cet hôte.

## 1. Le collecteur

La configuration [`deploy/siem/vector.yaml`](../../deploy/siem/vector.yaml) est éprouvée telle quelle en CI, avec Vector 0.64.0. Un autre collecteur convient s'il répond `2xx` **après** avoir écrit, et seulement alors.

Il faut trois fichiers dans `/etc/vector/tls/`. L'autorité `export-clients-ca.crt` ne doit signer que le certificat d'export de l'Audit Service : tout certificat qu'elle signe permet d'écrire dans le journal reçu. Pour la créer, sur une machine d'administration :

```sh
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 3650 \
  -subj "/CN=OpenBastion export clients" -keyout export-clients-ca.key -out export-clients-ca.crt
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
  -subj "/CN=openbastion-audit-export" -keyout export.key -out export.csr
openssl x509 -req -in export.csr -CA export-clients-ca.crt -CAkey export-clients-ca.key \
  -CAcreateserial -days 365 -out export.crt
```

- `export-clients-ca.crt` va au collecteur ; `export.crt` et `export.key` vont à l'Audit Service, lisibles par lui seul. Gardez `export-clients-ca.key` hors des deux machines.
- `collector.crt` et `collector.key` : un certificat de serveur au nom du collecteur, signé par l'autorité de votre choix.
- Créez `/var/log/openbastion` et `/var/lib/vector`, en `0700`, au compte qui lance Vector. Ces lignes disent qui a fait quoi : leur lecture est un droit sensible.

Vérifiez, puis lancez : `vector validate /etc/vector/vector.yaml`.

**Ne retirez jamais `acknowledgements`.** Sans ce réglage, Vector répond `200` à ce qu'il n'a pas pu écrire : la ligne est perdue et ne sera pas renvoyée. Ajoutez-le à **chaque** destination qui reçoit ces lignes, votre SIEM compris.

## 2. L'Audit Service

```sh
AUDIT_EXPORT_URL=https://collecteur.exemple:8443/openbastion
AUDIT_EXPORT_NAME=siem
AUDIT_EXPORT_CA_FILE=/etc/openbastion/export/collector-ca.crt    # l'autorité qui a signé collector.crt
AUDIT_EXPORT_CERT_FILE=/etc/openbastion/export/export.crt
AUDIT_EXPORT_KEY_FILE=/etc/openbastion/export/export.key
```

Redémarrez-le. Dans la seconde, le fichier du jour contient un battement et `audit.export_started`.

## 3. Les règles du SIEM

**Sans elles, une perte se voit mais personne ne la regarde.** [`deploy/siem/rules.sql`](../../deploy/siem/rules.sql) les donne en requêtes PostgreSQL éprouvées, à traduire dans le langage de votre SIEM.

| Règle | Ce qu'elle trouve | Quoi faire |
|---|---|---|
| `heartbeat_missing` | Aucun battement depuis 5 minutes | Regarder l'Audit Service, le réseau, puis le collecteur. Une coupure voulue ne se dit pas ici : `audit.export_stopped` reste en base, et n'arrive qu'à la reprise |
| `line_missing` | Un numéro absent, ou un lien de hash rompu | Chercher une erreur d'écriture chez le collecteur. Sans elle, traiter comme un effacement |
| `end_missing` | Un battement annonce une ligne qui n'est pas là | Comme `line_missing` |
| `number_reused` | Deux lignes différentes sous un même numéro | Une restauration de la base sans nouveau `AUDIT_EXPORT_NAME`, ou une réécriture du passé : lancer `verify-export` |
| `export_changed` | Export ouvert, changé d'hôte, arrêté ou en panne | Vérifier que quelqu'un l'attendait. Un arrêt ou une panne n'arrive qu'après la reprise : sur le moment, c'est `heartbeat_missing` qui parle |

- Mesurez l'âge du battement avec **l'heure de réception** du SIEM, pas avec le champ `at`.
- Nommez chaque série attendue dans `heartbeat_missing` : une série qui n'a jamais rien envoyé se voit alors aussi.

## 4. Vérifier de temps en temps

Une fois par mois, et après toute alerte `number_reused` :

```sh
cat /var/log/openbastion/audit-*.ndjson | DATABASE_URL=… audit-service verify-export --file -
```

C'est ce qui trouve un passé réécrit avec la vraie clé. Voir [« Vérifier ce que le SIEM a gardé »](audit-and-compliance.md#vérifier-ce-que-le-siem-a-gardé).

## Ce que cela ne couvre pas

- **Une ligne perdue après un `2xx` n'est jamais renvoyée.** Pour la retrouver : la base, ou une nouvelle série (autre `AUDIT_EXPORT_NAME`) avec `AUDIT_EXPORT_START=oldest`.
- **Une coupure de courant du collecteur** peut perdre les dernières lignes : Vector répond après avoir écrit, mais sans forcer l'écriture sur le disque. La mort du seul processus ne perd rien. Le trou se voit.
- **Vector ne supprime pas les vieux fichiers** : à vous de fixer leur durée de conservation et de surveiller le disque. S'il est plein, l'export s'arrête sans perte, et l'archivage de la base attend.
- **L'envoi de Vector vers votre SIEM** n'est pas éprouvé par le projet : seul le fichier l'est.
