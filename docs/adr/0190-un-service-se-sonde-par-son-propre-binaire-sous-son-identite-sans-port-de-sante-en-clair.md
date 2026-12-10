# ADR-0190 — Un service se sonde par son propre binaire, sous son identité ; aucun port de santé sans mTLS

**Statut** `Accepté` · 10 décembre 2026 · tranche la décision laissée ouverte par ADR-0010 (« port de santé distinct — décision ouverte ») et referme la limite correspondante de `docs/security/known-limitations.md`. Mis en œuvre dans la même PR. Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0190 accepté »).

**Contexte** — Les ports internes n'acceptent que le mTLS (ADR-0010). Une sonde HTTP de kubelet ne présente pas de certificat client et échoue sur ces ports. La documentation conseillait donc des sondes `tcpSocket`, qui prouvent qu'un port écoute, pas que le service répond. Elle laissait ouverte l'option d'un port de santé distinct, sans mTLS.

ADR-0072 a depuis donné à huit binaires une sous-commande `probe`. Lancée dans le conteneur du service, avec ses fichiers d'identité, elle interroge le port sur `127.0.0.1` sous l'identité du service, et attend cette même identité en face (`mtls.ProbeSelf`). C'est le contrôle de santé des images Compose sans shell. Deux services internes n'en avaient pas, mesuré :

- `session-broker probe` et `command-recorder probe` répondaient « unknown flag: --port » ;
- leurs conteneurs Compose n'avaient donc aucun contrôle de santé ;
- la Gateway démarrait sans attendre le Broker, et le proxy SSH, qui exige l'enregistrement, sans attendre un Command Recorder prêt.

**Décision**

1. **La sonde d'un service interne, c'est son binaire** : `<service> probe --port <port> --path <chemin>`, lancé dans son conteneur. En Compose, c'est le `healthcheck` ; en Kubernetes, une sonde `exec` :
   ```yaml
   readinessProbe:
     exec:
       command: ["/usr/local/bin/session-broker", "probe", "--port", "8084", "--path", "/healthz"]
   ```
   La sonde passe par le même mTLS que tout appelant. Elle n'ouvre ni port ni route sans authentification.
2. **Pas de port de santé distinct** : l'option ouverte par ADR-0010 est écartée.
3. **`session-broker` et `command-recorder`** reçoivent la sous-commande. Leur conteneur Compose reçoit un `healthcheck` : `/healthz` pour le Broker, `/readyz` pour le Recorder (« pourrait enregistrer maintenant », ADR-0008).
4. **Ordre de démarrage en Compose** :
   - le Command Recorder attend `pki`, PostgreSQL, Authorization et l'Audit Service ;
   - le proxy SSH, qui exige l'enregistrement, attend un Command Recorder prêt ;
   - la Gateway attend un Session Broker sain.
5. **La Gateway** garde son `/healthz` sur son écouteur public en HTTP. Une sonde `httpGet` du kubelet y suffit, et elle n'a pas de sous-commande `probe`.

**Conséquences**

- (+) Mesuré sur processus réels, dans `TestMTLS_TheWholeProductOverMutualTLS_…` : un nouveau sous-test lance la sonde de chacun des huit services internes, sous sa propre identité, contre le service vivant.
  - **Rouge avant** : `session-broker` et `command-recorder` échouent (« unknown flag: --port »).
  - **Vert après**, pour les huit services.
  - Sous l'identité `admin-cli`, la même sonde échoue pour chacun des huit.
  - **Mutant** : le Broker qui se sonde sous l'identité de l'Audit Service. Il est tué : le binaire refuse de démarrer avec l'identité d'un autre service.
- (+) `TestCompose_EveryInternalServiceIsProbedUnderItsOwnIdentity`, hermétique, exige que chaque service Go interne du fichier Compose ait un `healthcheck` qui lance la sonde de son propre binaire. Sur le fichier d'avant, il échoue pour exactement ces deux services ; il passe sur le nouveau.
- (−) **Non joué ici** : la pile Compose réelle et l'ordre de démarrage qu'elle tient (Docker absent du sandbox). Seule la CI les joue (`up --wait`).
- (−) **Aucun manifeste Kubernetes dans le dépôt** : la sonde `exec` est documentée, pas éprouvée sur un vrai kubelet.
- (−) Une sonde `exec` lance un processus à chaque période. Il est court : il charge l'identité, fait un aller-retour TLS, puis s'arrête. Il coûte pourtant plus qu'une sonde `httpGet`.
- (−) Base44 garde ses tests de socket (`/dev/tcp`) : ses services tournent par `go run`, sans binaire installé.
- (−) Un Command Recorder non prêt (base perdue) rend son conteneur non sain. Compose ne le redémarre pas pour autant, et le proxy SSH, déjà démarré, continue de refuser les sessions comme avant (ADR-0008).

**Alternatives envisagées**

- **Un port de santé distinct, sans mTLS** : une surface non authentifiée de plus par service, et une réponse qui renseigne quiconque atteint le réseau ; la sonde par le binaire donne la même information sans elle. Écarté.
- **Garder `tcpSocket`** : il prouve qu'un port écoute, pas qu'un service répond ni qu'il pourrait enregistrer. Écarté comme recommandation, mais il reste utilisable.
- **Un sidecar de sonde avec sa propre identité** : un conteneur et une identité de plus, que chaque service devrait admettre sur `/healthz`. La sonde par le binaire réutilise l'identité du service. Écarté.
