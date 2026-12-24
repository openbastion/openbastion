# ADR-0226 — Une session SSH peut s'ouvrir avec un certificat éphémère, propre au compte, à la place d'un mot de passe

**Statut** `Accepté` · proposé et accepté le 24 décembre 2026 par le propriétaire du projet (« Accepter ADR-0226 »), avec les cinq propositions de fin de document. Incrément (a) mis en œuvre le même jour ; (b) et (c) restent à faire.

**Contexte** — GAP-018. Le proxy SSH n'ouvre une cible qu'avec un mot de passe.

Relevé dans le code le 24 décembre 2026 :

- `sshcodec.Relay` n'a qu'une méthode, `ssh.PasswordCallback`. La cible reçoit donc le secret lui-même, à chaque session.
- Le Vault répond toujours `Type: "password"`. Le contrat prévoit un `credential_type`, que rien d'autre n'utilise pour SSH.
- Ce mot de passe est stocké scellé, doit tourner (ADR-0037, ADR-0040, ADR-0044), et reste valable tant qu'il n'a pas tourné.
- `pkg/transit` parle déjà à OpenBao, avec jeton ou AppRole (ADR-0049, ADR-0058).
- L'identifiant d'un compte est un texte libre : aucune forme ne lui est imposée.

**Mesuré** par une sonde non livrée : OpenBao 2.7.2, quatre vrais `sshd` (OpenSSH 9.6), le client Go du proxy.

| Essai | Résultat |
|---|---|
| Certificat au nom de `root`, deux cibles avec `TrustedUserCAKeys` | **les deux s'ouvrent** |
| Certificat au nom du compte 1, une ligne d'autorité par compte sur chaque cible | seule la cible du compte 1 s'ouvre |
| Certificat au nom de `root`, cible à ligne par compte | refusé |
| Identifiant contenant une virgule, `acc_1,root` | OpenBao signe **deux** noms, et la cible s'ouvre comme `root` |
| Motif `openbastion-*` dans `allowed_users` | non reconnu : seuls une liste exacte ou `*` marchent |
| Durée au-dessus du maximum, certificat d'hôte, aucun nom, extension en trop | OpenBao refuse chacun |
| Certificat expiré | nouvelle connexion refusée ; une session déjà ouverte continue |
| Restriction `source-address` à une autre adresse | refusé |
| Signature, 200 essais | médiane 0,9 ms, p95 1,2 ms, en local et sans TLS |

La proposition de l'analyse, un certificat « avec le principal du compte », était donc dangereuse si l'on y lit le nom Unix : **un seul certificat `root` ouvrirait toutes les cibles qui font confiance à l'autorité**. Un mot de passe volé, lui, n'ouvre qu'un compte.

Invariants touchés : ADR-0003 (le secret va du Vault au proxy, jamais au control plane), ADR-0008 (enregistrer ou refuser), ADR-0037 (rotation), ADR-0039 et ADR-0048 (reconnaître la cible avant d'envoyer), ADR-0097 (injection de secret), ADR-0115 (secrets en mémoire).

**Décision**

1. **Un compte SSH choisit sa façon de s'ouvrir** : `sshAuthentication` vaut `password` (défaut, rien ne change) ou `certificate`. Un compte `certificate` n'a **aucun secret stocké**.
2. **Le nom inscrit dans le certificat est celui du compte OpenBastion, jamais le nom Unix** : `openbastion-<identifiant du compte>`. L'identifiant doit alors suivre `[A-Za-z0-9_-]{1,64}` ; sinon le compte est refusé, ce qui ferme le cas de la virgule. Un certificat porte exactement un nom.
3. **La clé privée naît et meurt dans le proxy.** Pour chaque session SSH, le proxy tire une paire Ed25519 en mémoire et envoie la clé **publique** avec le jeton de scope. Le Vault rend un certificat, inutile sans la clé privée. Le proxy ne connaît pas d'avance le type du compte : il joint toujours une clé publique (32 µs), ignorée pour un compte à mot de passe.
4. **Le Vault fait signer par le moteur SSH d'OpenBao.** L'autorité ne quitte pas OpenBao. Le certificat porte :
   - le nom du point 2, et rien d'autre ;
   - l'identifiant de session comme `key_id` : le journal `sshd` de la cible nomme la session OpenBastion ;
   - une validité de 60 s par défaut (`SSH_CA_TTL_SECONDS`, 30 à 300), jamais au-delà de la fin de la session ; OpenBao ajoute 30 s dans le passé pour les horloges ;
   - la seule extension `permit-pty`. Ni agent, ni X11, ni redirection de port : les tunnels (ADR-0204) partent du proxy.
5. **La réponse d'OpenBao est vérifiée avant d'être rendue** : certificat d'utilisateur, clé publique demandée, un seul nom et le bon, validité dans les bornes, pas d'autre extension ni option que celles permises, signature de l'autorité épinglée dans `SSH_CA_PUBLIC_KEY_FILE`. Le proxy revérifie la clé et le nom. Un écart refuse la session.
6. **L'audit précède la livraison** : `vault.ssh_certificate_issued` porte le compte, la session, le numéro de série et l'échéance. S'il ne s'écrit pas, rien n'est rendu.
7. **La cible doit toujours être reconnue d'abord** (ADR-0039, ADR-0048). L'épinglage reste obligatoire, et le proxy compare toujours l'adresse.
8. **Aucun repli.** Sans OpenBao, ou si la cible refuse le certificat, la session est refusée. Un compte `certificate` ne reçoit jamais de mot de passe, et l'inverse non plus.
9. **Ce qui n'a pas de sens est refusé**, et non ignoré, pour un compte `certificate` : secret initial, rotation, compte de réconciliation (dans les deux sens), injection de secret dans la session.
10. **L'administrateur installe une ligne par compte**, que l'API rend prête à copier :

    ```text
    restrict,pty,cert-authority,principals="openbastion-acc_web1" ssh-ed25519 AAAA…
    ```

    Le guide la place dans un fichier **possédé par root** (`AuthorizedKeysFile /etc/ssh/openbastion/%u`) : dans son propre `~/.ssh`, l'utilisateur de la session pourrait ajouter sa clé et se passer du bastion. Le guide **déconseille `TrustedUserCAKeys` seul**, qui accepterait un certificat au nom de `root`.
11. **Configuration, tout ou rien** : `SSH_CA_MOUNT`, `SSH_CA_ROLE`, `SSH_CA_PUBLIC_KEY_FILE`, sur le même OpenBao et la même connexion que `TRANSIT_*`. Une configuration partielle est fatale. Au démarrage, le Vault fait signer une clé jetable et vérifie le résultat. Sans configuration, un compte `certificate` ne peut pas être créé.

```mermaid
sequenceDiagram
    participant B as Session Broker
    participant P as Proxy SSH
    participant V as Vault
    participant O as OpenBao
    participant A as Audit Service
    participant C as Cible
    B->>V: autoriser (session, compte)
    V-->>B: jeton de scope a usage unique
    B->>P: session et jeton
    P->>P: paire Ed25519 en memoire
    P->>V: jeton et cle publique
    V->>O: signer, nom du compte, 60 s
    O-->>V: certificat
    V->>V: verifier le certificat
    V->>A: vault.ssh_certificate_issued
    V-->>P: certificat et cle d'hote epinglee
    P->>C: verifier la cle d'hote
    P->>C: certificat et preuve de la cle
    P->>P: effacer la cle privee
```

**Qui est arrêté par quoi**

| Attaquant | Mot de passe, aujourd'hui | Certificat |
|---|---|---|
| Cible compromise mais reconnue | apprend le mot de passe | n'apprend rien de réutilisable |
| Copie de la base du Vault et de sa clé | tous les mots de passe | rien pour ces comptes |
| Proxy compromis | le mot de passe de chaque session qui passe, valable jusqu'à la rotation | une paire par session, valable 60 s, pour un seul compte |
| Certificat intercepté sans la clé privée | — | inutile |
| Vault compromis, ou son jeton OpenBao volé | tous les secrets | **peut signer pour tous les comptes `certificate`** tant que le jeton vit ; chaque signature reste dans l'audit d'OpenBao, si l'exploitant l'active |
| Autorité volée dans OpenBao | — | **toutes les cibles qui lui font confiance** |

**Conséquences**

- (+) Plus de secret à stocker, à faire tourner ni à sceller à nouveau pour ces comptes ; les mots de passe peuvent être coupés dans `sshd`.
- (+) Le journal de la cible nomme la session, sans rien demander à la cible.
- (−) **L'autorité devient la pièce la plus sensible.** La changer oblige à passer sur chaque cible ; deux lignes peuvent y cohabiter le temps du changement.
- (−) **OpenBao devient nécessaire à chaque ouverture**, comme il l'est déjà avec Transit. Une installation à clé locale (`KMS_KEY_HEX`) n'a pas cette fonction.
- (−) **Une ligne à installer par compte et par cible.** OpenBastion ne la pose pas.
- (−) `allowed_users` doit valoir `*` dans OpenBao, qui ne connaît pas les préfixes : la contrainte sur le nom tient au Vault et à la ligne de la cible. Qui le veut peut tenir une liste exacte, à compléter à chaque compte.
- (−) Une cible dont l'horloge avance de plus de 60 s, ou retarde de plus de 30 s, refuse la session.
- (−) L'échéance n'arrête pas une session ouverte : c'est le rôle d'ADR-0018 et d'ADR-0223.
- (−) Une fuite de la mémoire du proxy pendant la poignée de main donne une paire valable 60 s.
- (−) Pas de liste de révocation : 60 s la rendent inutile pour un certificat, pas pour l'autorité.
- (−) L'opérateur qui se sert de `sudo` avec le mot de passe du compte ne le peut plus : il faut une règle `NOPASSWD`, ou garder le compte en `password`.

**Alternatives envisagées**

- **Le nom Unix comme nom du certificat** : plus simple à installer (`TrustedUserCAKeys` suffit), mais un certificat `root` ouvre toutes les cibles. Écarté sur mesure.
- **Une clé privée SSH stockée au Vault** : la cible n'apprend plus le secret, mais il reste à stocker et à faire tourner.
- **Signer avec Transit, le Vault composant le certificat** : aucun moteur de plus. Mais Transit signe n'importe quels octets : un jeton volé ferait des certificats d'hôte, ou valables dix ans. Le moteur SSH refuse les deux.
- **Une autorité tenue par le Vault** : marche sans OpenBao, mais sa clé serait dans la mémoire du Vault.
- **La paire générée par le Vault** : évite d'envoyer une clé publique, mais une clé privée voyagerait.
- **`source-address` sur l'adresse du proxy, imposé** : arrête un certificat rejoué d'ailleurs, mais casse derrière un NAT. Laissé en option (question 4).

**Découpage**

- **(a)** Vault et proxy : le mode `certificate` à la création, la signature vérifiée, l'audit, les refus. Tests avec un vrai OpenBao et un vrai `sshd` : la cible d'un autre compte, une cible étrangère, un nom piégé, OpenBao arrêté.
- **(b)** Admin UI (créer un compte `certificate`, copier la ligne) et guide d'exploitation : autorité, droits, changement d'autorité.
- **(c)** Conversion d'un compte existant.

**Décidé par le propriétaire** (24 décembre 2026 : les cinq propositions sont retenues)

1. Le nom du compte OpenBastion dans le certificat, avec une ligne par compte sur la cible, plutôt que le nom Unix. *Proposé : oui ; c'est le point de sécurité central.*
2. Le moteur SSH d'OpenBao comme seule autorité, sans mode local. *Proposé : oui.*
3. Une validité de 60 s, réglable de 30 à 300. *Proposé : oui.*
4. `source-address` facultatif (`SSH_CA_SOURCE_ADDRESSES`), absent par défaut. *Proposé : oui.*
5. À la conversion d'un compte (c), **effacer** le mot de passe stocké, puisqu'il ne servira plus et que revenir en arrière en demandera un nouveau. *Proposé : oui ; c'est irréversible, et le mot de passe reste valable sur la cible tant que l'administrateur ne l'y coupe pas.*
