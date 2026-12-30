# Transport, contrats, identité

Comment les services se parlent, et ce qui ne doit pas être « réparé » sans demande. Les règles d'écriture des routes sont dans `rules/api-contracts.md`.

- **Le transport entre services est HTTP/JSON sous mTLS — décision ADR-0050 — sauf le flux vidéo gRPC d'ADR-0070.** `proto/` décrit les contrats ; les contrats ordinaires HTTP/JSON restent vérifiés par `test/integration/contract_test.go`. Le Video Recorder a du code Protobuf/gRPC généré pour l'ingestion bidirectionnelle et le replay ; toute nouvelle exception gRPC demande un ADR.
- **L'adresse d'un pair choisit TCP ou socket Unix (ADR-0235).** Un client se construit par `Runtime.Upstream`, et ses URL commencent par `BaseURL`, jamais par l'adresse configurée : `unix:///…` n'est pas une base d'URL. Une adresse reçue d'un autre service passe par `Runtime.UpstreamAt`, qui refuse une socket hors de `INTERNAL_SOCKET_DIR`. Un client gRPC passe par `Runtime.GRPCPeer`. Un `main` écoute par `Runtime.ListenFromEnv` ou `GRPCListenFromEnv`, pas en lisant `PORT`.
- TLS 1.3 mutuel entre services, `INTERNAL_TLS=required` par défaut. Le listener public du Gateway est en HTTP par défaut (le TLS se termine à l'arête), en TLS avec `PUBLIC_TLS_CERT_FILE` et `PUBLIC_TLS_KEY_FILE` (ADR-0241), sans certificat demandé au client.
- Un client HTTP interne n'est construit que pour des pairs déclarés (`mtls.Peer{URL, Service}`) : l'identité du pair est épinglée.
- Les contrats évoluent **de façon additive** uniquement (`docs/api/grpc/README.md` §1) ; une rupture exige un package `v2`. Un numéro de champ Protobuf supprimé est `reserved`, jamais réutilisé.
