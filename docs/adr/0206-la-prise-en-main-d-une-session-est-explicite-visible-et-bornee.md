# ADR-0206 — La prise en main d'une session est explicite, visible, attribuée et bornée

**Statut** `Accepté` · 22 décembre 2026. Décision approuvée par le propriétaire pour mise en œuvre. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)).

**Contexte** — Aucune capacité serveur ne permet à un administrateur d'agir dans la session d'un autre. Le prototype affiche une bannière que l'utilisateur peut masquer. Suppose ADR-0205. Écran [12](../ui/proposition-ui-ux/ecrans/12-admin-observation-prise-en-main.md).

**Décision**

1. Deux modes : partagé (les deux saisissent) et exclusif (les saisies du demandeur sont suspendues).
2. Droit distinct de l'observation, step-up MFA, motif, ticket, consentement par défaut, durée maximale de 15 minutes proposée.
3. Chaque entrée enregistrée porte son auteur. `session.takeover_started` précède la première entrée, `session.takeover_ended` clôt ; sans audit ni enregistrement, pas de prise en main.
4. Le contrôle revient au demandeur à la restitution, à l'échéance ou à la perte de l'administrateur.
5. La bannière du demandeur ne se masque pas. L'interface n'annonce un contrôle qu'après confirmation du serveur.
6. Refusé : prise en main silencieuse, saisie d'un secret par l'administrateur hors du mécanisme existant (ADR-0097), usage du presse-papiers au-delà de la politique du compte.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Les actions de l'administrateur s'exécutent sous le compte de la session : sur la cible, rien ne les distingue ; seule la trace d'OpenBastion le fait. L'enregistrement doit changer de format pour porter l'auteur. Risque de litige sur les responsabilités.

**Alternatives envisagées**

- **Terminer la session et ouvrir la sienne** : possible aujourd'hui, perd le contexte de l'utilisateur.
- **Mode exclusif seul** : plus simple à attribuer, mais empêche l'assistance conjointe.


## Précisions contractuelles — attribution et durée de prise en main

La durée maximale de 15 minutes est un plafond serveur non extensible par le client ; une politique peut imposer une durée plus courte. Le consentement du demandeur est explicite et renouvelé pour chaque prise en main, sauf politique de notification préalablement configurée et autorisée. Chaque événement d'entrée porte l'identité de l'acteur réel (demandeur ou administrateur) en plus de l'identité technique de la session. Le format d'enregistrement et les exports/replays préservent cette attribution sans fusionner les deux acteurs. La perte de l'audit ou de l'enregistrement interrompt immédiatement la prise en main et restitue le contrôle au demandeur. Le retour de contrôle est confirmé par le serveur, jamais déduit de la seule fermeture du panneau UI.

**24 décembre 2026, incrément (c)** — L'auteur est affiché à la relecture et exporté en CSV, par plages d'entrées consécutives calculées à la lecture depuis les marqueurs existants. Écarté : une table de plages écrite pendant la session (une seconde vérité à tenir juste) et l'envoi de chaque entrée au navigateur (des centaines de milliers de lignes par session).

**24 décembre 2026, incrément (d)** — La durée maximale d'une prise en main est un champ de la politique du compte, `takeoverMaxMinutes` (1 à 15, 15 par défaut), à côté de la politique d'observation dont la prise en main lit déjà l'activation et le consentement. Le Broker refuse une durée plus longue avant de consommer la preuve MFA et relit la politique à l'ouverture. Écarté : raccourcir en silence une demande trop longue (le demandeur consentirait à une autre durée que celle demandée) et une politique à part (un second droit, une seconde route, pour un seul nombre).

**24 décembre 2026, incrément (e)** — Les preuves sur vrais processus ont montré que la prise en main ne pouvait pas s'ouvrir (route absente, cookie jeté par le navigateur, flux coupé à la première image) : corrigé. Deux précisions : un proxy qui ne répond plus 30 secondes après l'échéance vaut fin de la prise en main (`proxy_lost`, écrit par le Broker, `proxy_confirmed=false`) ; la perte de l'audit ou de l'enregistrement termine la session entière, car le demandeur ne peut pas non plus saisir sans registre. Écarté : attendre sans fin la confirmation d'un proxy mort (la prise en main restait affichée active pour toujours).

**24 décembre 2026, incrément (f)** — Mise en service sur Docker Compose, désactivée par défaut. `SESSION_TAKEOVER_ENABLED` allume ensemble le Broker, le proxy et les deux interfaces : séparés, ils se combinent en états où un bouton mène à un refus. Le registre de la Gateway garde son propre réglage, car il dit où sont les tickets (`redis`) et non si la fonction est permise ; il a une identité Redis, un espace de clés, un mot de passe et une clé AES que ni le terminal SSH ni l'observation ne partagent. Un second facteur refusé est dit tel (`403`) et non plus « indisponible ». Écarté : exiger les secrets Redis au démarrage de toute installation (une mise à jour échouerait pour une fonction éteinte) et allumer la fonction par défaut maintenant que ses preuves sont vertes (saisir sous le compte d'un autre reste un choix de l'exploitant).

**25 décembre 2026, fin auditée une seule fois** — `session.takeover_ended` est dû dans la transaction qui termine la prise en main (`session_shadow_audit_outbox`, déjà utilisée par l'observation), puis écrit par la passe suivante du Broker, toutes les 2 secondes. Avant, l'événement partait avant la transition : deux Brokers qui terminaient la même prise en main l'écrivaient deux fois. Une fin qui ne peut pas devoir son événement n'a pas lieu ; un Broker qui meurt juste après laisse l'événement à l'autre. La livraison est « au moins une fois » : une répétition porte le même `outbox_event_id`. Écarté : garder la ligne verrouillée (`FOR UPDATE SKIP LOCKED`) pendant l'appel à l'Audit (une transaction ouverte et la session bloquée le temps d'un appel réseau) ; un bail pris sur la ligne avant d'écrire (une migration et un second mécanisme de reprise, et un doublon encore possible, sans identifiant commun, si le Broker meurt entre l'écriture et la transition).

**25 décembre 2026, réponse auditée une seule fois** — L'accord, le refus et la bannière affichée sont dus au journal dans la transaction qui les enregistre (`session_shadow_audit_outbox`), comme la fin. Avant, l'événement partait avant la transition : deux réponses simultanées en écrivaient deux, parfois « accepté » et « refusé », alors qu'une seule comptait. En échange, l'ouverture fait d'abord écrire tout ce qui est dû pour la session, ou refuse (`503`) : rien ne s'ouvre sur un accord absent du journal. Conséquence : Audit arrêté, une réponse est acceptée (elle était refusée), et c'est l'ouverture qui attend. Écarté : un événement de plus pour dire laquelle des deux réponses a perdu (le journal affirmerait d'abord un accord qui n'a pas eu lieu) ; garder la ligne verrouillée pendant l'appel à l'Audit (la session bloquée le temps d'un appel réseau).
