# ADR-0204 — Un tunnel SSH ne s'ouvre que par politique de compte, et le bastion reste le seul saut

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Le proxy SSH n'accepte que des canaux `session` : `direct-tcpip` et le transfert de port sont rejetés. Ouvrir un tunnel, c'est faire passer un trafic dont aucune commande ne s'enregistre, ce qui déroge à ADR-0008. L'accès aux réseaux isolés relève de l'agent réseau (ADR-0103 et 0105, proposés). **À ne mettre en œuvre que si le besoin est confirmé.**

**Décision**

1. Seul le transfert local (`direct-tcpip`) peut s'ouvrir, vers une liste fermée d'hôtes et de ports déclarée sur le compte. Vide par défaut : refusé.
2. Chaque ouverture est autorisée (ressource et action, ADR-0114) et auditée **avant** d'être servie, avec destination ; la fermeture porte les volumes. Audit indisponible : refus.
3. Accepter cet ADR vaut dérogation explicite à ADR-0008 pour ce seul canal, et le dit à l'audit.
4. Le tunnel finit avec la session.
5. Restent refusés : transfert distant (`tcpip-forward`), proxy dynamique vers une destination libre, agent forwarding, X11, `ProxyJump` configurable par l'utilisateur.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Le contenu du tunnel n'est ni enregistré ni inspecté. Un service atteint par le tunnel échappe aux contrôles de session. La portée réseau du proxy doit s'élargir aux destinations déclarées.

**Alternatives envisagées**

- **Garder le refus** : l'invariant reste entier ; les services annexes passent par leur propre accès.
- **Déclarer chaque service comme une cible de proxy dédié** : enregistrement propre au protocole, au prix d'un proxy par protocole.


## Précisions contractuelles — confinement des destinations

La destination d'un tunnel provient exclusivement de la liste fermée administrée sur le compte ; l'hôte et le port demandés par le client sont comparés à cette liste côté proxy et ne sont jamais interprétés comme une autorisation. La résolution DNS est effectuée côté serveur. Pour éviter le DNS rebinding, le proxy valide toutes les adresses résolues et se connecte à une adresse validée sans refaire une résolution implicite après contrôle. Les destinations loopback, link-local, multicast et les endpoints de métadonnées d'infrastructure sont refusés par défaut ; les adresses privées d'entreprise restent possibles si elles sont explicitement déclarées. Les règles réseau egress doivent limiter le proxy aux seules plages nécessaires. Chaque ouverture et fermeture reste corrélée à la session ; l'événement préalable doit être acquitté avant l'ouverture du canal. Le contenu du tunnel demeure hors enregistrement et hors inspection, conformément à la limite explicitement reconnue par cet ADR.
