-- ADR-0238: accounts that open a shell in a pod of a Kubernetes cluster. The column holds the pinned
-- authority and name of the cluster, the namespace, the pod, the container and the shell; NULL for any
-- other protocol.
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS kubernetes JSONB;

ALTER TABLE privileged_accounts DROP CONSTRAINT IF EXISTS privileged_accounts_kubernetes;
ALTER TABLE privileged_accounts ADD CONSTRAINT privileged_accounts_kubernetes
    CHECK ((protocol = 'kubernetes') = (kubernetes IS NOT NULL));
