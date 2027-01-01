# openbastion-agent

L'agent d'un site isolé (ADR-0250). Il appelle Agent Control, attend, et joint la cible demandée si la liste locale le permet. Il n'ouvre aucun port, n'exécute rien et ne lit rien de ce qu'il relaie.

| Commande | Fait |
|---|---|
| `openbastion-agent enroll [--file f]` | Crée la clé et utilise le jeton, lu dans le fichier ou sur l'entrée standard |
| `openbastion-agent run` | Relaie, jusqu'à SIGTERM |
| `openbastion-agent version` | Donne la version |

Dans `--dir`, `/etc/openbastion-agent` par défaut :

| Fichier | Contenu |
|---|---|
| `agent.key` | La clé privée, `0600` ; refusée si d'autres peuvent la lire |
| `agent.json` | L'adresse et l'autorité d'Agent Control, le site, le nom |
| `allowed-targets` | Ce que le site permet : un réseau et ses ports par ligne. Vide, rien. Relu à chaque connexion. |

Installation pas à pas : [sites isolés](../../docs/administration/remote-sites.md).
