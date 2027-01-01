# Agent Control

Reçoit les agents installés dans les sites isolés, et donne aux proxys une connexion vers une cible de ces sites (ADR-0250). Il ne parle aucun protocole de cible, n'appelle pas le Vault et ne voit que du trafic chiffré.

```text
agent du site ══► port public ┐
                              ├─ Agent Control ──► Authorization · Audit Service · PostgreSQL
Gateway, SSH Proxy ──► interne ┘
```

## Ce qu'il garantit

- **Seule une clé du registre ouvre une liaison**, sans reprise de session TLS ; elle est relue en base à chaque tunnel.
- **L'audit d'abord** : sans lui, ni site, ni agent, ni jeton, ni tunnel.
- **Un tunnel reste dans son site** : jamais l'agent d'un autre.
- **Une révocation coupe** les liaisons et les tunnels, tout de suite ici, en 5 s sur les autres instances ; un tunnel en cours d'ouverture n'est pas rendu.
- **Registre illisible** : aucun nouveau tunnel, les ouverts tombent après 60 s.
- **La parole d'un agent est marquée** (`said_by`) ; les octets sont comptés ici.

## Les paquets

| Paquet | Rôle |
|---|---|
| `cmd/agent-control` | configuration et démarrage |
| `internal/domain` | sites, agents, présence, événements |
| `internal/application` | `service.go` administre ; `hub.go` tient les liaisons et les tunnels |
| `internal/interfaces` | `http.go`, routes internes ; `agents.go`, port public ; `callers.go`, qui appelle quoi |
| `internal/infrastructure` | registre PostgreSQL ou mémoire, clients mTLS |

Les réglages sont dans [la configuration](../../../docs/deployment/configuration.md#agent-control-et-lagent-adr-0250), le mode d'emploi dans [les sites isolés](../../../docs/administration/remote-sites.md), et l'architecture dans [`agent-framework.md`](../../../docs/architecture/agent-framework.md).
