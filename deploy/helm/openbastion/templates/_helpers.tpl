{{/* The table of services.yaml, without those of a family that is off; the values of each beside it. */}}
{{- define "ob.services" -}}
{{- $out := dict -}}
{{- $families := merge (dict "discovery" .Values.targetDiscovery "sites" .Values.remoteSites "hosts" .Values.monitoredHosts) .Values.proxies -}}
{{- range $name, $s := .Files.Get "services.yaml" | fromYaml -}}
{{- if or (not $s.family) (index $families (default "" $s.family) | default dict).enabled -}}
{{- $_ := set $out $name (merge (dict "values" (index $.Values.services $name | default dict)) $s) -}}
{{- end -}}
{{- end -}}
{{- toYaml $out -}}
{{- end -}}

{{- define "ob.replicas" -}}{{ if or (eq .name "audit-service") .s.clusterToken }}1{{ else }}{{ .s.values.replicas | default 1 }}{{ end }}{{- end -}}

{{- define "ob.secret" -}}{{ .s.values.secret | default (printf "openbastion-%s" .name) }}{{- end -}}

{{- define "ob.certificate" -}}{{ index .root.Values.certificates.secrets .name | default (printf "openbastion-%s-tls" .name) }}{{- end -}}

{{- define "ob.selector" -}}
app.kubernetes.io/part-of: openbastion
app.kubernetes.io/component: {{ .name }}
{{- end -}}

{{- define "ob.labels" -}}
{{ include "ob.selector" . }}
app.kubernetes.io/name: {{ .name }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .root.Chart.Name .root.Chart.Version }}
{{- end -}}

{{/* The keys of a service's Secret it is given: the required ones, those a feature needs, those declared. */}}
{{- define "ob.secretKeys" -}}
{{- $secrets := .s.secrets | default dict -}}
{{- $keys := concat ($secrets.required | default list) (.s.values.optionalSecretKeys | default list) -}}
{{- if eq .name "api-gateway" -}}
{{- range $registry := include "ob.registries" .root | fromYamlArray -}}
{{- $keys = concat $keys (list (printf "%s_REDIS_PASSWORD" $registry) (printf "%s_REDIS_ENCRYPTION_KEY" $registry)) -}}
{{- end -}}
{{- end -}}
{{- $keys | uniq | toYaml -}}
{{- end -}}

{{/* The registries the Gateways share in Redis (ADR-0215, ADR-0241 §16): never in memory here. */}}
{{- define "ob.registries" -}}
{{- $out := list -}}
{{- if .Values.features.webTerminal }}{{ $out = append $out "SSH_TERMINAL" }}{{ end -}}
{{- if .Values.features.shadow }}{{ $out = append $out "SHADOW_ATTACH" }}{{ end -}}
{{- if .Values.features.takeover }}{{ $out = append $out "TAKEOVER_ATTACH" }}{{ end -}}
{{- if or .Values.proxies.screen.enabled .Values.proxies.database.enabled }}{{ $out = append $out "SCREEN_ATTACH" }}{{ end -}}
{{- $out | toYaml -}}
{{- end -}}

{{- define "ob.container" -}}
securityContext:
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities: {drop: [ALL]}
image: "{{ .Values.image.repository }}@{{ .Values.image.digest }}"
imagePullPolicy: IfNotPresent
{{- end -}}

{{- define "ob.env" -}}
{{- $root := .root -}}{{- $s := .s -}}{{- $name := .name -}}
{{- $v := $root.Values -}}
{{- $env := dict "INTERNAL_TLS" "required" "INSTALLATION_NAME" $v.installationName "TLS_TRUST_DOMAIN" $v.trustDomain
      "TLS_CERT_FILE" "/pki/tls.crt" "TLS_KEY_FILE" "/pki/tls.key" "TLS_CA_FILE" "/pki/ca.crt" -}}
{{- if or $s.port $s.public }}{{ $_ := set $env "PORT" (toString ($s.port | default 8443)) }}{{ end -}}
{{- $all := $root.Files.Get "services.yaml" | fromYaml -}}
{{- $on := include "ob.services" $root | fromYaml -}}
{{- range $variable, $callee := $s.calls -}}
{{- if or (hasKey $on $callee) (not (index $all $callee).family) }}{{ $_ := set $env $variable (printf "https://%s:%v" $callee (hasSuffix "_GRPC_URL" $variable | ternary (index $all $callee).grpcPort (index $all $callee).port)) }}{{ end -}}
{{- end -}}
{{- if $s.grpcPort }}{{ $_ := set $env "GRPC_PORT" (toString $s.grpcPort) }}{{ end -}}
{{- if $s.database -}}
{{- $pool := toString ($s.values.poolConnections | default 10) -}}
{{- $_ := set $env "DB_POOL_MAX_OPEN_CONNS" $pool }}{{ $_ := set $env "DB_POOL_MAX_IDLE_CONNS" $pool -}}
{{- end -}}
{{- if has "targets" ($s.uses | default list) -}}
{{- $_ := set $env "TARGET_ALLOWED_CIDRS" (join "," $v.network.allowedTargetCIDRs) -}}
{{- $_ := set $env "TARGET_DENIED_CIDRS" (join "," (concat $v.network.clusterCIDRs $v.network.deniedTargetCIDRs | uniq)) -}}
{{- $_ := set $env "POD_NAMESPACE" $root.Release.Namespace -}}
{{- $opened := list -}}
{{- range $v.network.clusterServices }}{{ $opened = append $opened (printf "%s.%s.svc.%s:%v=%s" .name .namespace $v.network.clusterDomain (int .port) .clusterIP) }}{{ end -}}
{{- $_ := set $env "TARGET_CLUSTER_SERVICES" (join "," $opened) -}}
{{- end -}}
{{- if and $v.targetDiscovery.enabled (or $s.clusterToken (eq $name "password-vault")) -}}
{{- $_ := set $env "TARGET_DISCOVERY_NAMESPACES" (join "," $v.targetDiscovery.namespaces) -}}
{{- if $s.clusterToken -}}
{{- $_ := set $env "TARGET_DISCOVERY_TOKEN_FILE" "/cluster/token" }}{{ $_ := set $env "TARGET_DISCOVERY_API_CA_FILE" "/cluster/ca.crt" -}}
{{- else if $v.targetDiscovery.cluster.address -}}
{{- $_ := set $env "TARGET_DISCOVERY_CLUSTER_ADDRESS" $v.targetDiscovery.cluster.address -}}
{{- $_ := set $env "TARGET_DISCOVERY_CLUSTER_SERVER_NAME" $v.targetDiscovery.cluster.serverName -}}
{{- $_ := set $env "TARGET_DISCOVERY_CLUSTER_CA_FILE" "/cluster/ca.crt" -}}
{{- end -}}
{{- end -}}
{{- if or $s.proxy $s.drains }}{{ $_ := set $env "PROXY_DRAIN_SECONDS" (toString $v.proxies.drainSeconds) }}{{ end -}}
{{- with $s.agents -}}
{{- $_ := set $env (printf "%s_LISTEN" .prefix) (printf ":%v" .port) }}{{ $_ := set $env (printf "%s_PUBLIC_ENDPOINT" .prefix) (index $v .values).publicEndpoint -}}
{{- end -}}
{{- if eq $name "agent-control" }}{{ $_ := set $env "AGENT_CONTROL_INSTANCE" "$(POD_NAME)" }}{{ end -}}
{{- if eq $name "host-telemetry" }}{{ $_ := set $env "HOST_TELEMETRY_BASTION_ADDRESSES" (join "," $v.monitoredHosts.bastionAddresses) }}{{ end -}}
{{- if and $s.proxy (ne $name "ssh-proxy") -}}
{{- $_ := set $env (printf "%s_PROXY_PUBLIC_ENDPOINT" $s.proxy) (printf "$(POD_NAME).%s:%v" $name $s.port) -}}
{{- end -}}
{{- if eq $name "authentication" "password-vault" }}{{ $_ := set $env "SKIP_DEMO_SEED" "1" }}{{ end -}}
{{- if eq $name "session-broker" -}}
{{- range $proxy, $p := include "ob.services" $root | fromYaml -}}
{{- if $p.proxy -}}
{{- $addresses := list -}}
{{- range $i := until (int ($p.values.replicas | default 1)) }}{{ $addresses = append $addresses (printf "https://%s-%d.%s:%v" $proxy $i $proxy $p.port) }}{{ end -}}
{{- $_ := set $env (printf "%s_PROXY_URLS" $p.proxy) (join "," $addresses) -}}
{{- end -}}
{{- end -}}
{{- $_ := set $env "RDP_ENABLED" (toString $v.features.rdp) }}{{ $_ := set $env "SESSION_TAKEOVER_ENABLED" (toString $v.features.takeover) -}}
{{- end -}}
{{- if eq $name "ssh-proxy" -}}
{{- $_ := set $env "SSH_PORT" "2222" }}{{ $_ := set $env "RECORDING_POLICY" "required" -}}
{{- $_ := set $env "SSH_PUBLIC_ENDPOINT" (replace "{index}" "$(POD_INDEX)" $v.proxies.ssh.publicEndpoint) -}}
{{- $_ := set $env "SSH_WEB_SFTP_ENABLED" (toString $v.features.webSFTP) -}}
{{- end -}}
{{- if eq $name "rdp-vnc-proxy" -}}
{{- $_ := set $env "RDP_ENABLED" (toString $v.features.rdp) }}{{ $_ := set $env "RDPVNC_TAKEOVER_ENABLED" (toString $v.features.takeover) -}}
{{- end -}}
{{- if eq $name "kubernetes-proxy" }}{{ $_ := set $env "KUBERNETES_ENABLED" "true" }}{{ end -}}
{{- if and (eq $name "database-proxy") $v.proxies.database.native.engines -}}
{{- $listen := list }}{{ $public := list -}}
{{- range $engine, $e := $v.proxies.database.native.engines -}}
{{- $listen = append $listen (printf "%s=:%v" $engine (int $e.port)) }}{{ $public = append $public (printf "%s=%s" $engine (replace "{index}" "$(POD_INDEX)" $e.publicEndpoint)) -}}
{{- end -}}
{{- $_ := set $env "DATABASE_NATIVE_LISTEN" (join "," $listen) }}{{ $_ := set $env "DATABASE_NATIVE_PUBLIC_ENDPOINT" (join "," $public) -}}
{{- $_ := set $env "DATABASE_NATIVE_TLS_CERT_FILE" "/native/tls.crt" }}{{ $_ := set $env "DATABASE_NATIVE_TLS_KEY_FILE" "/native/tls.key" -}}
{{- end -}}
{{- if eq $name "video-recorder" }}{{ $_ := set $env "S3_CREATE_BUCKET" "false" }}{{ end -}}
{{- if eq $name "audit-service" -}}
{{- $_ := set $env "AUDIT_ANCHOR_FILE" "/var/lib/openbastion/anchors/anchors.jsonl" -}}
{{- if hasKey ($s.values.settings | default dict) "AUDIT_RETENTION_MONTHS" }}{{ $_ := set $env "AUDIT_ARCHIVE_DIR" "/var/lib/openbastion/archives" }}{{ end -}}
{{- end -}}
{{- if eq $name "api-gateway" -}}
{{- $_ := set $env "PUBLIC_TLS_CERT_FILE" "/public/tls.crt" }}{{ $_ := set $env "PUBLIC_TLS_KEY_FILE" "/public/tls.key" -}}
{{- $_ := set $env "TRUSTED_PROXY_CIDRS" (join "," $v.network.trustedProxyCIDRs) -}}
{{- $_ := set $env "ADMIN_UI_DIR" "/usr/local/share/openbastion/admin-ui" }}{{ $_ := set $env "USER_PORTAL_DIR" "/usr/local/share/openbastion/user-portal" -}}
{{- $_ := set $env "WEB_SSH_TERMINAL_ENABLED" (toString $v.features.webTerminal) }}{{ $_ := set $env "WEB_SSH_SFTP_ENABLED" (toString $v.features.webSFTP) -}}
{{- $stores := dict "SSH_TERMINAL" (list "WEB_SSH_TERMINAL_STORE" "openbastion" "ssh-terminal") "SHADOW_ATTACH" (list "WEB_SHADOW_ATTACH_STORE" "openbastion-shadow" "shadow-attach")
      "TAKEOVER_ATTACH" (list "WEB_TAKEOVER_ATTACH_STORE" "openbastion-takeover" "takeover-attach") "SCREEN_ATTACH" (list "WEB_SCREEN_ATTACH_STORE" "openbastion-screen" "screen-attach") -}}
{{- range $registry := include "ob.registries" $root | fromYamlArray -}}
{{- $store := index $stores $registry -}}
{{- $_ := set $env (index $store 0) "redis" -}}
{{- $_ := set $env (printf "%s_REDIS_ADDR" $registry) $v.redis.address -}}
{{- $_ := set $env (printf "%s_REDIS_USERNAME" $registry) (index $store 1) -}}
{{- $_ := set $env (printf "%s_REDIS_NAMESPACE" $registry) (printf "openbastion:gateway:%s" (index $store 2)) -}}
{{- $_ := set $env (printf "%s_REDIS_TLS_SERVER_NAME" $registry) ($v.redis.serverName | default (regexReplaceAll ":[0-9]+$" $v.redis.address "")) -}}
{{- $_ := set $env (printf "%s_REDIS_TLS_CA_FILE" $registry) "/redis/ca.crt" -}}
{{- $_ := set $env (printf "%s_REDIS_TLS_CERT_FILE" $registry) "/pki/tls.crt" -}}
{{- $_ := set $env (printf "%s_REDIS_TLS_KEY_FILE" $registry) "/pki/tls.key" -}}
{{- end -}}
{{- end -}}
{{- range $key, $value := $s.values.settings }}{{ $_ := set $env $key (kindIs "float64" $value | ternary (printf "%v" (int64 $value)) (toString $value)) }}{{ end -}}
{{- range $key := $s.values.files }}{{ $_ := set $env $key (printf "/files/%s" $key) }}{{ end -}}
{{- $secret := include "ob.secret" . -}}
{{- $keys := include "ob.secretKeys" . | fromYamlArray -}}
{{- range $keys }}{{ if hasSuffix "_FILE" . }}{{ $_ := set $env . (printf "/keys/%s" .) }}{{ end }}{{ end -}}
- name: POD_NAME
  valueFrom: {fieldRef: {fieldPath: metadata.name}}
{{- if $s.proxy }}
- name: POD_INDEX
  valueFrom: {fieldRef: {fieldPath: "metadata.labels['apps.kubernetes.io/pod-index']"}}
{{- end }}
{{- range $key, $value := $env }}
- {name: {{ $key }}, value: {{ $value | quote }}}
{{- end }}
{{- range $keys }}
{{- if not (hasSuffix "_FILE" .) }}
- name: {{ . }}
  valueFrom: {secretKeyRef: {name: {{ $secret }}, key: {{ . }}}}
{{- end }}
{{- end }}
{{- end -}}
