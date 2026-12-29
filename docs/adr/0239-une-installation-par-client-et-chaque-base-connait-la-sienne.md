# ADR-0239 — Un client a sa propre installation, et chaque base refuse les services d'une autre

**Statut** `Accepté` · 29 décembre 2026 · par le propriétaire du projet (« Implémente l'ADR-0127 et GAP-007… »), qui a choisi « Une installation par client » parmi les modèles d'isolation proposés. Mis en œuvre le même jour.

**Contexte** — GAP-007 : rien ne dit comment servir plusieurs clients, ni ne prouve que l'un ne voit pas l'autre.

Relevé dans le code le 29 décembre 2026 :

- 60 tables, environ 505 requêtes SQL, 117 routes publiques et 68 appels internes ne connaissent aucun client. Aucune table n'a de sécurité par ligne.
- Séparer des clients dans une même installation demanderait de filtrer chacun de ces points. Un seul oubli livrerait les accès privilégiés d'un client à un autre.
- Deux installations ont déjà des autorités, des clés et des bases distinctes, si l'exploitant les tire séparément. Rien ne le vérifiait : un service démarrait sans rien dire sur la base d'un autre client, et y appliquait ses migrations. L'Authorization Service y aurait servi les politiques d'un autre.

**Décision**

1. **Le client est l'installation.** Chacun a ses services, sa base PostgreSQL, son autorité interne, ses clés, son stockage d'enregistrements, son journal d'audit et ses utilisateurs. Il n'existe pas de champ « client » dans le produit, et aucune console commune.
2. **Une installation a un nom**, `INSTALLATION_NAME` : 1 à 40 minuscules, chiffres et tirets, sans tiret au bord. Le premier service qui ouvre une base avec un nom l'y inscrit (table `openbastion_installation`, une ligne).
3. **Un service refuse la base d'une autre installation**, avant de lire ou d'écrire quoi que ce soit. Un service sans nom refuse aussi une base nommée. La règle est dans `pkg/migrate`, par où passent les neuf services qui ont un schéma.
4. **Une installation sans nom continue de marcher** comme avant. Elle peut recevoir un nom à tout moment, au démarrage suivant.
5. **L'outillage tire des installations distinctes.** `init.sh --name <client> --gateway-port … --ssh-port …` écrit, en plus des secrets, un projet Compose, un domaine de confiance et des ports propres. `check-installations.sh` compare les fichiers de plusieurs installations et échoue si l'une partage avec une autre un secret, un nom, un domaine, un port, un domaine WebAuthn ou une clé Transit. Il nomme les variables, jamais leurs valeurs.
6. **Un nom d'hôte public par installation.** Un navigateur envoie les cookies d'un hôte à tous ses ports : deux clients sur le même nom, à deux ports, verraient passer les cookies l'un de l'autre.
7. **Renommer est un geste d'administrateur de base de données**, jamais une option de démarrage : une option rendrait la garde contournable par la même erreur de configuration qu'elle attrape.

*Réponses aux points de l'analyse d'écarts (§5.4)*

| Point | Réponse |
|---|---|
| Frontière d'administration et de politique | L'installation |
| Identité globale ou locale | Locale. Une personne qui sert deux clients a deux comptes |
| Secrets et clés | Tirés par installation ; un secret scellé recopié ailleurs ne s'ouvre pas |
| Enregistrements et objets | Un stockage et ses identifiants par installation |
| Index, cache, exports, notifications | Par installation ; Redis, l'export SIEM et les webhooks sont configurés dans chacune |
| Opérateur global | N'existe pas dans le produit. L'hébergeur administre les machines |
| Délégation et accès d'urgence | À l'intérieur d'une installation seulement |
| Migration d'une installation existante | Elle devient celle d'un client en recevant un nom |

**Conséquences**

- (+) **Mesuré, avant** (rouge) : les services d'une installation démarraient sur la base de l'autre. La Gateway refusait de démarrer sans dire pourquoi ; elle le dit maintenant.
- (+) **Mesuré, après** : `TestPostgresFlow_TwoInstallations_NothingOfOneOpensTheOther` fait tourner deux installations complètes, neuf processus réels chacune sous mTLS, avec les mêmes noms d'utilisateurs, les mêmes rôles et le même identifiant de compte. Dans les deux sens, l'autre refuse : jetons, tickets, les 18 certificats de service sur les huit écouteurs internes, un certificat signé par erreur par la mauvaise autorité, un service pointé sur la mauvaise base, un secret scellé recopié. L'audit ne nomme rien de l'autre.
- (+) Aucune requête existante ne change, et le produit garde un seul modèle à comprendre.
- (−) Chaque client coûte une pile complète : services, PostgreSQL, Redis, stockage objet, certificats, sauvegardes et mises à jour.
- (−) **Sur une même machine, l'isolation s'arrête au noyau et à Docker.** Qui administre la machine voit tous les clients. Des clients qui ne doivent pas partager cette confiance ont des machines séparées.
- (−) Sur une même machine, les images portent la même étiquette : reconstruire pour un client change la version que l'autre prendra à son prochain `up`.
- (−) **Un fichier de secrets recopié en entier** sur une autre machine emporte aussi le nom : la garde n'y voit rien. `check-installations.sh` le voit si on lui donne les deux fichiers.
- (−) La garde protège d'une erreur, pas d'un attaquant : qui peut écrire dans la base peut changer le nom.
- (−) Aucune vue d'ensemble de plusieurs clients, et un événement exporté vers un SIEM ne nomme pas son installation : à distinguer par la destination ou par le collecteur.

**Alternatives envisagées**

- **Un champ « client » dans chaque table, filtré par le code** : environ 505 requêtes à changer et à garder justes ; un oubli est une fuite d'accès privilégiés.
- **La même chose avec la sécurité par ligne de PostgreSQL** : rattrape une requête oubliée, mais ni les clés, ni les enregistrements, ni les proxies, ni l'audit. À reconsidérer si le coût par client devient bloquant.
- **Une base par client derrière des services communs** : un service compromis tiendrait les clés et les connexions de tous.
- **Le domaine de confiance comme nom** : sa valeur par défaut est la même partout, donc deux installations oubliées se ressembleraient sans qu'on le voie.
- **Refuser de démarrer sans nom** : arrêterait toutes les installations existantes à la mise à jour.
