#!/bin/sh
# One command of the administration CLI in an installation on Kubernetes (ADR-0241), in a pod of its own
# that is deleted after it. The image and the trust domain are those the installation runs.
#
#   printf '%s\n' "$PASSWORD" | deploy/helm/admin-cli.sh NAMESPACE user create -username alice -roles platform-admin,vault-admin
#   deploy/helm/admin-cli.sh NAMESPACE audit verify-chain </dev/null
#
# A password is read from standard input, never from an argument. The identity is that of the Secret
# openbastion-admin-cli-tls (ADMIN_CLI_SECRET for another name).
set -eu
if [ "$#" -lt 3 ]; then
  echo "usage: $0 NAMESPACE COMMAND SUBCOMMAND [ARGUMENTS]" >&2
  exit 2
fi
namespace=$1 command=$2 subcommand=$3
shift 3
case "$command" in
  audit) set -- "$command" "$subcommand" -audit https://audit-service:8082 "$@" ;;
  *) set -- "$command" "$subcommand" -authn https://authentication:8086 "$@" ;;
esac
read_deployment() { kubectl -n "$namespace" get deployment authentication -o "jsonpath=$1"; }
image=$(read_deployment '{.spec.template.spec.containers[0].image}')
domain=$(read_deployment '{.spec.template.spec.containers[0].env[?(@.name=="TLS_TRUST_DOMAIN")].value}')
pull=$(read_deployment '{.spec.template.spec.imagePullSecrets[0].name}')
if [ -n "$pull" ]; then pull='"imagePullSecrets":[{"name":"'"$pull"'"}],'; fi
name=admin-cli-$$
exec kubectl -n "$namespace" run "$name" --rm -i --quiet --restart=Never --image="$image" \
  --labels=app.kubernetes.io/part-of=openbastion,app.kubernetes.io/component=admin-cli \
  --override-type=strategic --overrides='{"spec":{"automountServiceAccountToken":false,"enableServiceLinks":false,"serviceAccountName":"openbastion",'"$pull"'
    "securityContext":{"runAsNonRoot":true,"runAsUser":65532,"runAsGroup":65532,"fsGroup":65532,"seccompProfile":{"type":"RuntimeDefault"}},
    "containers":[{"name":"'"$name"'","securityContext":{"allowPrivilegeEscalation":false,"readOnlyRootFilesystem":true,"capabilities":{"drop":["ALL"]}},
      "env":[{"name":"INTERNAL_TLS","value":"required"},{"name":"TLS_TRUST_DOMAIN","value":"'"$domain"'"},{"name":"TLS_CERT_FILE","value":"/pki/tls.crt"},
        {"name":"TLS_KEY_FILE","value":"/pki/tls.key"},{"name":"TLS_CA_FILE","value":"/pki/ca.crt"}],
      "volumeMounts":[{"name":"pki","mountPath":"/pki","readOnly":true}]}],
    "volumes":[{"name":"pki","secret":{"secretName":"'"${ADMIN_CLI_SECRET:-openbastion-admin-cli-tls}"'","defaultMode":288}}]}}' \
  --command -- /usr/local/bin/openbastion-cli "$@"
