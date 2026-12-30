# Identité des services (mTLS interne)

Tous les appels entre services sont en TLS 1.3, avec certificat des deux côtés (ADR-0010). Chaque service lit son identité dans des fichiers PEM :

| Variable | Rôle |
|---|---|
| `INTERNAL_TLS` | `required` (défaut) ou `disabled`. **Un service sans certificat refuse de démarrer.** `disabled` supprime toute authentification entre services : développement uniquement, avertissement à chaque démarrage. Toute autre valeur est une erreur fatale. |
| `TLS_CERT_FILE`, `TLS_KEY_FILE` | Certificat (chaîne, feuille en premier) et clé privée **du service**. |
| `TLS_CA_FILE` | Autorités de confiance (un ou plusieurs certificats). |
| `TLS_TRUST_DOMAIN` | Domaine de confiance, `openbastion.local` par défaut. Le même pour tous les services d'une installation, un autre pour chaque installation (ADR-0239). |
| `TLS_RELOAD_INTERVAL` | Fréquence maximale de relecture des fichiers, `5s` par défaut. |

**Forme de l'identité.** Le certificat de chaque service porte **un seul SAN URI**, `spiffe://<domaine>/<service>`, avec pour `<service>` l'un de : `api-gateway`, `authentication`, `authorization`, `session-broker`, `workflow-service`, `ssh-proxy`, `password-vault`, `audit-service`, `command-recorder`, et `admin-cli` pour l'outillage opérateur (qui n'a accès qu'à la création d'utilisateurs et à la vérification de la chaîne d'audit). Il doit servir et authentifier un client (`serverAuth` et `clientAuth`) et porter, comme noms DNS ou adresses IP, ceux sous lesquels les autres services le joignent : ils vérifient l'adresse qu'ils composent. Un service joint par une socket Unix (ADR-0235) est vérifié sous son nom de service : son certificat doit porter ce nom DNS, par exemple `password-vault`, ce que fait `openbastion-pki`. **Un service refuse le certificat d'un autre service**, même valide. Avec SPIRE, enregistrer les identités sous cette forme (un seul segment de chemin).

**Petit site ou développement : `openbastion-pki`.**

```sh
make pki                                   # autorité + une identité par service, dans .pki/
# ou, sans make :
openbastion-pki all --dir /etc/openbastion/pki --trust-domain bastion.example.com --ttl 168h
openbastion-pki issue --dir … --service password-vault --dns vault.openbastion.svc --ip 10.0.0.12 --ttl 24h
```

Chaque service reçoit `<dir>/<service>/cert.pem` et `key.pem` (clé en 0600) et la même `<dir>/ca.pem`. La clé de l'autorité (`ca-key.pem`) **ne doit atteindre aucun service** : elle reste sur la machine qui émet. Les certificats durent 7 jours par défaut : relancer la commande les **renouvelle** sans redémarrage (voir ci-dessous) et conserve l'autorité.

**Renouveler un certificat.** Remplacer les fichiers du service (clé d'abord, puis certificat — `openbastion-pki issue` et cert-manager le font). Le service les reprend au plus tard après `TLS_RELOAD_INTERVAL`, sans redémarrage, et journalise `mtls: reloaded the identity of <service>`. Un fichier invalide (autre autorité, autre service, clé qui ne correspond pas) est **refusé** — `mtls: NOT reloading … keeping the current one` — et le service garde son identité actuelle : renouveler avec une erreur ne casse pas un service qui tourne, mais il faut lire le journal pour s'en apercevoir.

**Surveiller l'échéance.** Un certificat expiré est une panne : les pairs refusent le service. Le service journalise `mtls: the certificate of <service> expires at … — renew it` quand il reste 20 % de sa durée de vie, et `… EXPIRED …` à l'échéance. Alerter sur ces deux messages, **et** sur l'échéance des fichiers eux-mêmes (par exemple `openssl x509 -enddate -noout -in cert.pem`), car un service qui ne tourne plus ne journalise rien.

**Remplacer l'autorité** (compromission, ou fin de vie de l'autorité) — dans cet ordre, sans interruption :

1. Créer la nouvelle autorité ; mettre **les deux** certificats d'autorité dans le fichier `TLS_CA_FILE` de chaque service. Chaque service accepte immédiatement les certificats de l'une et de l'autre.
2. Réémettre l'identité de chaque service depuis la nouvelle autorité.
3. Retirer l'ancienne autorité du bundle. **Un service refuse de retirer l'autorité qui a signé son propre certificat** (`does not chain to the CA bundle`) : l'étape 2 doit être faite avant. À cet instant, tout certificat de l'ancienne autorité — y compris un certificat volé — cesse d'être accepté. C'est le remplacement de l'autorité, pas une liste de révocation, qui répond à une compromission.

## L'écouteur public de la Gateway (ADR-0241)

Par défaut, la Gateway écoute en HTTP clair : le TLS des personnes se termine au proxy inverse. **Si la Gateway et ce proxy ne sont pas sur la même machine, chiffrez aussi ce trajet** : les jetons des utilisateurs y passent.

| Variable | Rôle |
|---|---|
| `PUBLIC_TLS_CERT_FILE` | Certificat (chaîne, feuille en premier) que la Gateway présente aux navigateurs ou au proxy inverse. Il doit porter un nom DNS ou une adresse IP. |
| `PUBLIC_TLS_KEY_FILE` | Sa clé privée. |

- **Les deux ou aucune.** Une seule des deux, un fichier illisible, un certificat expiré, sans nom d'hôte ou qui n'est pas pour un serveur arrêtent la Gateway au démarrage. Elle ne retombe jamais en clair.
- **Le port ne change pas** (`PORT`), et n'accepte plus que du TLS 1.2 ou 1.3. Aucun certificat n'est demandé au client. Adaptez le proxy inverse et la sonde de santé : `https`.
- **Le certificat est relu sans redémarrage**, comme les autres (`TLS_RELOAD_INTERVAL`). Un remplaçant inutilisable est refusé et journalisé ; la Gateway garde le précédent.
- **Ce n'est pas l'identité interne** de la Gateway (`TLS_CERT_FILE`), qui sert à ses appels vers les autres services. N'utilisez pas le même certificat.
- `TRUSTED_PROXY_CIDRS` reste nécessaire : le TLS ne dit pas qui est le client derrière le proxy.

## Copier les clés d'un Secret Kubernetes (ADR-0241)

Certaines clés doivent n'être lisibles que par leur propriétaire (`0600` ou `0400`), sinon le service refuse de démarrer. Un `Secret` monté pour un utilisateur non privilégié est lisible par un groupe. Chaque service sait donc copier ses clés, dans un conteneur d'initialisation de la même image :

```sh
/usr/local/bin/session-broker copy-keys --from /secrets --to /keys   # /keys : un emptyDir « medium: Memory »
```

Chaque fichier est copié en `0400`, en entier ou pas du tout, et les noms copiés sont journalisés, jamais les contenus. Un dossier vide, un fichier vide ou de plus de 1 Mio sont des échecs. **Changer une clé demande de redémarrer le pod.** Les certificats mTLS n'ont pas besoin de copie : montez-les directement, pour qu'ils soient relus à chaud.

## Sondes

Les sondes HTTP du kubelet ne présentent pas de certificat client. Utiliser une sonde `exec` du binaire du service, qui interroge son port sous sa propre identité (ADR-0190) : `["/usr/local/bin/session-broker", "probe", "--port", "8084", "--path", "/healthz"]` (`/readyz` pour le Command Recorder et le Video Recorder). Sans `--port`, la sonde interroge chaque adresse où le service écoute (ADR-0235). N'ouvrir aucun port de santé sans mTLS. Voir `docs/deployment/high-availability.md`.
