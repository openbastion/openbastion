# ADR-0211 — Le catalogue porte l'état et les tags des cibles, mesurés et déclarés côté serveur

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — `GET /me/accounts` ne donne ni état, ni latence, ni tag. Les prototypes affichent des états et des latences inventés. Le navigateur ne doit jamais joindre une cible, et la portée réseau d'un proxy se limite à la cible de la session en cours. Écran [02](../ui/proposition-ui-ux/ecrans/02-portail-ressources.md).

**Décision**

1. Un composant dédié, avec sa propre politique réseau, sonde le port de la cible à intervalle borné. Les proxies de session ne sondent pas.
2. Le catalogue gagne des champs facultatifs : état (`inconnu`, `joignable`, `injoignable`), heure de la mesure, tags déclarés par un administrateur. Aucune adresse n'est ajoutée.
3. Mesure absente ou périmée : `inconnu`. Jamais « en ligne » par défaut.
4. Éteint par défaut.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Un composant qui joint toutes les cibles est une cible de choix et s'oppose à la portée réseau minimale. Un port ouvert ne prouve pas qu'une session réussira. Le trafic de sonde apparaît dans les journaux des cibles.

**Alternatives envisagées**

- **Dernier résultat de connexion réelle** : aucune sonde ni portée réseau nouvelle, mais une information souvent ancienne. À préférer si la sonde est jugée trop exposante.
- **Sonde depuis le navigateur** : connexion directe, refusée.


## Précisions contractuelles — fraîcheur, provenance et portée réseau

Chaque état expose l'instant de mesure, l'origine de la sonde et une durée de fraîcheur définie par la configuration serveur. Une mesure absente, expirée, interrompue ou issue d'une erreur devient `inconnu` ; le client ne peut ni fabriquer ni prolonger un état. Les tags sont des métadonnées déclarées et modifiables par une autorité disposant du droit adéquat ; ils sont distincts des résultats de sonde et leur provenance est conservée.

Le composant de sondage n'accepte aucune destination fournie par le navigateur. Les cibles et ports proviennent de l'inventaire de confiance et d'une configuration de sondage administrée ; la résolution DNS et la validation d'adresse sont faites côté serveur, avec protection contre le rebinding et contrôle des redirections/résolutions successives. Les destinations de métadonnées cloud, loopback, link-local et multicast sont refusées sauf exception d'infrastructure explicitement documentée et contrôlée. Les réseaux privés d'entreprise restent possibles lorsqu'ils sont explicitement déclarés dans l'inventaire. Une politique egress dédiée, des quotas de débit/concurrence et une liste de ports fermée limitent la portée du composant. Les résultats n'affichent pas l'adresse de la cible et ne garantissent pas qu'une session pourra être établie.
