# ADR-0234 — Une session changée pendant une panne de l'Audit se répare par ses révisions signées

**Statut** `Accepté, mis en œuvre` · 25 décembre 2026 · demandé (« Rédiger cet ADR ») puis accepté (« Accepter ADR-0234 ») par le propriétaire du projet

**Contexte** — Limite écrite dans ADR-0116 §5 : une ligne de session en avance d'une seule révision sur sa tête se répare, un écart plus grand est refusé. Mesuré le 25 décembre 2026 sur `e48e135`, avec un vrai Session Broker, un vrai Audit Service et deux bases PostgreSQL (Vault simulé) :

- **Une panne de l'Audit suffit, sans aucune action humaine.** Cinq sessions actives ont expiré pendant que l'Audit était arrêté. Dix secondes après son retour, **cinq sur cinq** répondent `500` « the session's metadata failed its integrity check ». Une session témoin, expirée Audit en marche, répond `200`.
- **Deux tâches de fond font les deux changements.** Le balayage marque la session expirée (révision 2). Le Broker prévient le Vault, qui accepte sans l'Audit, puis efface sa dette (révision 3). Rien n'est attesté : la ligne a deux révisions d'avance.
- **Rien ne répare la session.** Aucun accès n'est accordé à tort, mais :
  - elle n'est plus lisible ;
  - si c'est un break-glass, sa revue obligatoire (ADR-0193) ne peut plus être faite, car elle commence par cette lecture ;
  - une rotation de la clé des métadonnées ne se termine plus : la ligne n'est pas re-signée, donc l'ancienne clé est toujours dite nécessaire (ADR-0116 §7).
- **C'est une fausse alerte de sécurité.** Le guide de dépannage demande de traiter ce `500` comme un incident.

Pourquoi l'écart est refusé : le Broker ne garde que la dernière révision. Celles du milieu sont perdues, et l'Audit n'accepte que la révision qui suit sa tête.

ADR et invariants touchés : ADR-0116 §5, §6 et §7, ADR-0044, ADR-0193 ; invariant « audit fail-closed ».

**Décision**

1. **Le Broker garde chaque révision jusqu'à son attestation.** Une table `session_metadata_unattested` reçoit une entrée par révision, dans la transaction qui change la session : identifiant, révision, digest de la révision précédente, digest de celle-ci, identifiant de clé, MAC, date. Sans l'entrée, le changement n'a pas lieu.
2. **Chaque entrée est signée** par HMAC-SHA-256 sous la clé des métadonnées, dans un domaine séparé (`openbastion/session-metadata-unattested/v1\0`). PostgreSQL ne détient pas cette clé : écrire dans la table ne permet pas d'en fabriquer une.
3. **Une ligne en avance se répare par une chaîne complète, ou pas du tout.** Le Broker vérifie la ligne, puis exige :
   - une entrée pour chaque révision, de la tête exclue à la ligne incluse ;
   - un MAC valide sur chacune ;
   - un digest précédent égal à celui de l'entrée d'avant, et à celui de la tête pour la première ;
   - un digest de la dernière égal à celui de la ligne.

   Il atteste alors chaque révision, dans l'ordre, puis compare de nouveau la ligne à sa tête.
4. **Tout autre cas reste refusé** : entrée absente, altérée, venue d'une autre session ou d'une autre suite de changements, Audit muet.
5. **L'Audit Service ne change pas.** Il n'accepte toujours que la révision qui suit sa tête, et son journal garde une attestation par révision, sans trou.
6. **La réparation est la même partout** : lecture, écriture concurrente et tâche de fond. Elle remplace les deux chemins actuels, l'attestation de la seule révision d'avance et l'attente des attestations en route.
7. **Une tâche de fond répare sans attendre une lecture.** À chaque balayage, elle reprend les entrées de plus d'une minute, par lots bornés. Une session qu'elle ne peut pas réparer est nommée dans le journal du Broker.
8. **Une entrée attestée est supprimée.** En marche normale, la table est presque vide.
9. **La rotation de clé attend aussi les entrées** : l'ancienne clé n'est dite inutile que si plus aucune ligne ni aucune entrée ne la porte.
10. **La migration `021` ajoute la table, rien d'autre.** Idempotente, sans fenêtre de maintenance.
11. **Les sessions déjà bloquées le restent.** Leurs révisions du milieu n'existent plus ; rien ne prouve ce qui s'est passé entre la tête et la ligne.

```mermaid
sequenceDiagram
    participant B as Session Broker
    participant P as PostgreSQL
    participant U as Audit Service
    Note over U: en panne
    B->>P: expiration : ligne r2 et entrée r1 vers r2
    B->>P: Vault prévenu : ligne r3 et entrée r2 vers r3
    Note over U: de retour, tête à r1
    B->>P: ligne r3 et ses entrées
    B->>B: MAC de chacune, suite continue de r1 à r3
    B->>U: attester r2, puis r3
    B->>P: supprimer les entrées attestées
    alt une entrée manque ou ne suit pas
        B->>B: refus, comme aujourd'hui
    end
```

**Ce que chaque attaque donne**, pour quelqu'un qui peut écrire dans la base du Broker

| Geste | Résultat |
|---|---|
| Remettre une ligne plus ancienne que la tête | refusée, inchangé |
| Fabriquer ou modifier une entrée | MAC faux, refusée |
| Reprendre une entrée d'une autre session ou d'une autre suite | la suite se rompt, refusée |
| Supprimer des entrées | session refusée : un blocage, qu'il peut déjà causer en altérant la ligne |
| Pendant la panne, remettre la dernière ligne attestée | **acceptée, comme aujourd'hui** |

**Conséquences attendues**

- (+) Une panne de l'Audit ne bloque plus les sessions qui finissent pendant ce temps : elles se réparent à son retour.
- (+) Un `500` d'intégrité redevient un vrai signal.
- (+) Aucune garantie d'ADR-0116 n'est affaiblie : chaque révision reste signée, attestée une par une et dans l'ordre avant tout usage.
- (−) **Un changement fait pendant une panne peut toujours être annulé en base sans être vu**, tant qu'il n'est pas attesté : la tête ne le connaît pas. Cette limite existe déjà ; cet ADR ne la corrige pas.
- (−) **Une écriture de plus par changement de session, et une suppression ensuite.** Le coût est à mesurer avant la livraison.
- (−) Après une longue panne, l'Audit reçoit d'un coup les attestations en retard. Les lots les étalent.
- (−) Pendant une mise à jour progressive, un ancien Broker n'écrit pas d'entrée. S'il change une session pendant une panne, elle reste bloquée comme aujourd'hui.
- (−) Une session qui n'a encore aucune tête est toujours attestée à sa révision du moment, comme aujourd'hui.

**Vérifications exigées avant `Accepté, mis en œuvre`**

- La mesure du contexte, sur processus réels : rouge avant, cinq sessions sur cinq lisibles après, y compris une revue de break-glass faite ensuite.
- Chaque ligne du tableau des attaques a son test, et chaque garde est tuée par une mutation.
- Broker arrêté entre deux attestations ; deux Brokers qui réparent ensemble ; panne au milieu d'une rotation de clé.
- Le journal de l'Audit contient chaque révision, une seule fois, et sa chaîne se vérifie.
- Le coût d'un changement de session, avant et après, avec PostgreSQL et mTLS.

**Alternatives envisagées**

- **Accepter un saut dans l'Audit**, puisque la ligne est signée : plus court, sans table, et cela débloquerait aussi les sessions déjà touchées. Mais le journal aurait des trous, et rien ne prouverait que la ligne descend de la tête. C'est affaiblir ADR-0116 §5.
- **Retarder le second changement tant que le premier n'est pas attesté** : quelques lignes suffisent pour la notification au Vault. Mais une session approuvée juste avant la panne, puis expirée pendant, resterait bloquée ; et une fin de session ne doit jamais attendre l'Audit.
- **Ne rien changer pendant une panne** : une session expirée ou révoquée resterait active. C'est le contraire de la sûreté.
- **Une commande d'opérateur qui remet la tête au niveau de la ligne** : elle donnerait à une personne le moyen d'effacer une vraie altération.
- **Mettre l'attestation en file dans l'Audit** : il est justement en panne.
- **Ne rien faire et corriger le guide** : les revues de break-glass concernées resteraient impossibles.

**Questions tranchées par le propriétaire**

| Question | Réponse retenue |
|---|---|
| Ajouter une table et une écriture par changement de session, pour ne rien céder sur l'intégrité ? | oui |
| Laisser refusées les sessions déjà bloquées avant la livraison ? | oui ; les débloquer demanderait de croire une ligne sans preuve |
| Livrer en une seule fois, sans variable pour l'activer ? | oui ; une panne ne prévient pas |

**Mise en œuvre** (25 décembre 2026)

- **Où** : migration `021_session_metadata_unattested.sql`, `domain/metadata_unattested.go`, `infrastructure/unattested_store.go`.
- **Deux précisions, pour les mises à jour progressives** :
  - Une ligne en avance d'**une seule** révision **sans aucune entrée** se répare encore selon ADR-0116 §5 : un Broker d'avant cet ADR l'a écrite. Supprimer l'entrée d'un changement unique ne bloque donc pas la session ; elle reste celle que sa signature et sa tête désignent.
  - Quand des entrées manquent, le Broker regarde encore jusqu'à six fois en 100 ms avant de refuser : elles ont pu être attestées et supprimées entre-temps, ou venir d'un ancien Broker.
- **En plus** : le balayage nomme une session dont une entrée est plus récente que la ligne. C'est la trace d'une ligne remise en arrière pendant la panne, si l'auteur a laissé l'entrée. La session reste lisible, comme dit plus haut.
- **Prouvé sur processus réels** (`session_metadata_outage_test.go`, deux Brokers) : avec l'ancien Broker, cinq sessions sur cinq répondent `500` et la revue aussi ; avec le nouveau, cinq sur cinq répondent `200`, la revue est enregistrée, et le journal contient chaque révision une fois, dans l'ordre, sa chaîne vérifiée.
- **Attaques** : chaque ligne du tableau est jouée sur PostgreSQL, sauf la dernière, limite connue. 24 gardes retirées une à une, 24 vues par les tests.
- **Coût d'un changement de session**, PostgreSQL et mTLS sur la même machine, trois passages de 1 000 changements : médiane de 3,4 à 3,6 ms avant, de 3,9 à 4,9 ms après.
- **Non mesuré** : la durée du rattrapage après une très longue panne. Le balayage traite 200 sessions au plus par passage, toutes les 30 secondes par défaut ; une session lue avant est réparée aussitôt.
