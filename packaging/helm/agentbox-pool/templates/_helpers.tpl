{{/* Names. 53 characters leaves room for the longest suffix (-postgres) in a 63-character DNS label. */}}
{{- define "agentbox-pool.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 53 | trimSuffix "-" -}}
{{- end -}}

{{- define "agentbox-pool.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 53 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 53 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 53 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "agentbox-pool.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Labels every object has, and the ones that pick a component's pods. Call with (dict "ctx" . "component" "hub"). */}}
{{- define "agentbox-pool.labels" -}}
helm.sh/chart: {{ include "agentbox-pool.chart" .ctx }}
{{ include "agentbox-pool.selectorLabels" . }}
app.kubernetes.io/version: {{ .ctx.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .ctx.Release.Service }}
{{- end -}}

{{- define "agentbox-pool.selectorLabels" -}}
app.kubernetes.io/name: {{ include "agentbox-pool.name" .ctx }}
app.kubernetes.io/instance: {{ .ctx.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{/* Images: the tag defaults to the chart's appVersion, which the release workflow sets to the image's. */}}
{{- define "agentbox-pool.hubImage" -}}
{{- if .Values.server.enabled -}}
{{- $repo := default .Values.hub.image.repository .Values.server.image.repository -}}
{{- $tag := default (printf "%s-server" (default .Chart.AppVersion .Values.hub.image.tag)) .Values.server.image.tag -}}
{{- printf "%s:%s" $repo $tag -}}
{{- else -}}
{{- printf "%s:%s" .Values.hub.image.repository (default .Chart.AppVersion .Values.hub.image.tag) -}}
{{- end -}}
{{- end -}}

{{/* AgentBox server (server.enabled): one hub, which owns its data volume. */}}
{{- define "agentbox-pool.serverChecks" -}}
{{- if and .Values.server.enabled (ne (int .Values.hub.replicas) 1) -}}
{{- fail (printf "server.enabled: an AgentBox server is one hub (its daemon owns the data volume), but hub.replicas is %v: set hub.replicas=1" .Values.hub.replicas) -}}
{{- end -}}
{{- if and .Values.server.enabled (include "agentbox-pool.encrypted" .) (not .Values.encryption.server.existingSecret) -}}
{{- fail "encryption with server.enabled: the server's own AgentBox can't reach encrypted runners without a connect key. Make one (agentbox pool key connect server < runner.key), put it in a Secret and set encryption.server.existingSecret." -}}
{{- end -}}
{{- end -}}

{{- define "agentbox-pool.runnerImage" -}}
{{- printf "%s:%s" .Values.runner.image.repository (default .Chart.AppVersion .Values.runner.image.tag) -}}
{{- end -}}

{{/* The hub inside the cluster: what runner pods and KEDA use. */}}
{{- define "agentbox-pool.hubServiceURL" -}}
{{- printf "http://%s-hub.%s.svc:%d" (include "agentbox-pool.fullname" .) .Release.Namespace (int .Values.hub.service.port) -}}
{{- end -}}

{{/* The Secret that holds the DSN (and, for the Postgres this chart runs, its password). */}}
{{- define "agentbox-pool.databaseSecretName" -}}
{{- if and (eq .Values.database.mode "external") .Values.database.external.existingSecret -}}
{{- .Values.database.external.existingSecret -}}
{{- else -}}
{{- printf "%s-database" (include "agentbox-pool.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "agentbox-pool.databaseSecretKey" -}}
{{- if and (eq .Values.database.mode "external") .Values.database.external.existingSecret -}}
{{- .Values.database.external.existingSecretKey -}}
{{- else -}}
dsn
{{- end -}}
{{- end -}}

{{/* The Postgres password: the one given, the one the Secret already holds, or a new one. */}}
{{- define "agentbox-pool.postgresPassword" -}}
{{- if .Values.database.postgres.password -}}
{{- .Values.database.postgres.password -}}
{{- else -}}
{{- $existing := lookup "v1" "Secret" .Release.Namespace (printf "%s-database" (include "agentbox-pool.fullname" .)) -}}
{{- if and $existing (hasKey $existing.data "password") -}}
{{- index $existing.data "password" | b64dec -}}
{{- else -}}
{{- randAlphaNum 32 -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/* The runner secret's Secret, and whether there is one yet. */}}
{{- define "agentbox-pool.runnerSecretName" -}}
{{- default (printf "%s-runner" (include "agentbox-pool.fullname" .)) .Values.runnerSecret.existingSecret -}}
{{- end -}}

{{- define "agentbox-pool.runnerEnabled" -}}
{{- if or .Values.runnerSecret.existingSecret .Values.runnerSecret.value -}}true{{- end -}}
{{- end -}}

{{/* Refuse to render runners that cannot start: with KEDA on and no runner secret the ScaledJob would silently vanish (an upgrade without it once left a pool with no runners). A hub with no runners is keda.enabled=false. */}}
{{- define "agentbox-pool.requireRunnerSecret" -}}
{{- if and .Values.keda.enabled (not (include "agentbox-pool.runnerEnabled" .)) -}}
{{- fail "keda.enabled is true but there is no runner secret, so no runner pods (ScaledJob) would be installed. Set runnerSecret.existingSecret (or runnerSecret.value), or set keda.enabled=false to run the hub with no runners. On `helm upgrade`, keep earlier values with --reset-then-reuse-values." -}}
{{- end -}}
{{- end -}}

{{/* The pool's runner key (encryption in values.yaml): the Secret named, or the chart's own. */}}
{{- define "agentbox-pool.encrypted" -}}
{{- if or .Values.encryption.existingSecret .Values.encryption.value -}}true{{- end -}}
{{- end -}}

{{- define "agentbox-pool.encryptionSecretName" -}}
{{- default (printf "%s-runner-key" (include "agentbox-pool.fullname" .)) .Values.encryption.existingSecret -}}
{{- end -}}

{{/* The replicas' shared secret (cluster.go): the Secret named, or the chart's own. */}}
{{- define "agentbox-pool.internalSecretName" -}}
{{- default (printf "%s-hub-internal" (include "agentbox-pool.fullname" .)) .Values.hub.internalSecret.existingSecret -}}
{{- end -}}

{{- define "agentbox-pool.internalSecretKey" -}}
{{- if .Values.hub.internalSecret.existingSecret -}}
{{- .Values.hub.internalSecret.key -}}
{{- else -}}
secret
{{- end -}}
{{- end -}}

{{/* The chart's own: the one the Secret already holds, or a new one. */}}
{{- define "agentbox-pool.internalSecret" -}}
{{- $existing := lookup "v1" "Secret" .Release.Namespace (printf "%s-hub-internal" (include "agentbox-pool.fullname" .)) -}}
{{- if and $existing (hasKey $existing.data "secret") -}}
{{- index $existing.data "secret" | b64dec -}}
{{- else -}}
{{- randAlphaNum 48 -}}
{{- end -}}
{{- end -}}

{{/*
The runner pools, resolved, as a JSON list (fromJsonArray): one KEDA ScaledJob
each, and the hub's pool config (AGENTBOX_HUB_POOLS). With runner.pools empty it
is one pool, "default", made of runner.* exactly as before runner.pools.
Each pool's nodeSelector, tolerations, affinity, runtimeClassName and resources,
when the entry has the key, replace runner.*'s wholesale (a merged nodeSelector
would keep runner.*'s arm64); docker is merged over runner.docker.
*/}}
{{- define "agentbox-pool.runnerPools" -}}
{{- $fullname := include "agentbox-pool.fullname" . -}}
{{- $r := .Values.runner -}}
{{- $named := gt (len ($r.pools | default list)) 0 -}}
{{- $entries := $r.pools | default (list (dict "name" "default")) -}}
{{- $seen := dict -}}
{{- $out := list -}}
{{- range $i, $p := $entries -}}
{{- $name := required (printf "runner.pools[%d].name is required" $i) $p.name -}}
{{- if not (regexMatch "^[a-z0-9]([-a-z0-9]{0,18}[a-z0-9])?$" $name) -}}
{{- fail (printf "runner.pools[%d].name %q: lowercase letters, digits and '-', at most 20 characters (it is in the ScaledJob's name)" $i $name) -}}
{{- end -}}
{{- if hasKey $seen $name -}}
{{- fail (printf "runner.pools: %q is named twice" $name) -}}
{{- end -}}
{{- $_ := set $seen $name true -}}
{{- if $p.default -}}
{{- with $seen.defaultPool -}}
{{- fail (printf "runner.pools: %q and %q both set default: at most one pool is the default" . $name) -}}
{{- end -}}
{{- $_ := set $seen "defaultPool" $name -}}
{{- end -}}
{{- $scaledJob := $p.scaledJobName | default (ternary (printf "%s-runner" $fullname) (printf "%s-runner-%s" $fullname $name) (eq $name "default")) -}}
{{- if hasKey $seen (printf "scaledJob/%s" $scaledJob) -}}
{{- fail (printf "runner.pools: two pools have the ScaledJob %q" $scaledJob) -}}
{{- end -}}
{{- $_ := set $seen (printf "scaledJob/%s" $scaledJob) true -}}
{{- $nodeSelector := ternary $p.nodeSelector $r.nodeSelector (hasKey $p "nodeSelector") | default dict -}}
{{- $docker := mergeOverwrite (deepCopy $r.docker) (deepCopy ($p.docker | default dict)) -}}
{{- $resources := deepCopy (ternary $p.resources $r.resources (hasKey $p "resources") | default dict) -}}
{{- if $docker.enabled -}}
{{- $resources = mergeOverwrite $resources (deepCopy ($docker.resources | default dict)) -}}
{{- end -}}
{{- $descriptor := deepCopy (ternary ($p.descriptor | default dict) ($r.descriptor | default dict) $named) -}}
{{- if and (not (hasKey $descriptor "arch")) (index $nodeSelector "kubernetes.io/arch") -}}
{{- $_ := set $descriptor "arch" (index $nodeSelector "kubernetes.io/arch") -}}
{{- end -}}
{{- $runtimeClass := ternary $p.runtimeClassName $r.runtimeClassName (hasKey $p "runtimeClassName") | default "" -}}
{{- if not (hasKey $descriptor "isolation") -}}
{{- if not $runtimeClass -}}
{{- $_ := set $descriptor "isolation" "runc" -}}
{{- else if contains "kata" $runtimeClass -}}
{{- $_ := set $descriptor "isolation" "kata" -}}
{{- end -}}
{{- end -}}
{{- $out = append $out (dict
    "name" $name
    "default" (not (not $p.default))
    "scaledJob" $scaledJob
    "pendingQuery" (ternary (printf "?pool=%s" $name) "" $named)
    "nodeSelector" $nodeSelector
    "tolerations" (ternary $p.tolerations $r.tolerations (hasKey $p "tolerations") | default list)
    "affinity" (ternary $p.affinity $r.affinity (hasKey $p "affinity") | default dict)
    "runtimeClassName" $runtimeClass
    "resources" $resources
    "docker" $docker
    "maxReplicaCount" (int (ternary $p.maxReplicaCount $.Values.keda.maxReplicaCount (hasKey $p "maxReplicaCount")))
    "descriptor" $descriptor) -}}
{{- end -}}
{{- toJson $out -}}
{{- end -}}

{{/*
What the hub is told about its pools (AGENTBOX_HUB_POOLS, hub.ParsePools):
name, default (only when true), maxRunners and the descriptor's description, arch, isolation, spot,
nodeSize and cost. A cost gets "runner", the pool's own requests as runner.yaml
makes them, as strings (a NodeCost's quantities are), so that the hub works out
how many of this pool's runners fit on one of its nodes.
*/}}
{{- define "agentbox-pool.hubPools" -}}
{{- $out := list -}}
{{- range $pool := include "agentbox-pool.runnerPools" . | fromJsonArray -}}
{{- $d := $pool.descriptor -}}
{{- $p := dict "name" $pool.name "maxRunners" (int $pool.maxReplicaCount) -}}
{{- if $pool.default }}{{ $_ := set $p "default" true }}{{ end -}}
{{- if include "agentbox-pool.encrypted" $ }}{{ $_ := set $p "encrypted" true }}{{ end -}}
{{- range $k := list "description" "arch" "isolation" "spot" "nodeSize" -}}
{{- if hasKey $d $k }}{{ $_ := set $p $k (index $d $k) }}{{ end -}}
{{- end -}}
{{- with $d.cost -}}
{{- $requests := dict -}}
{{- range $k, $v := ($pool.resources.requests | default dict) }}{{ $_ := set $requests $k (toString $v) }}{{ end -}}
{{- $node := dict -}}
{{- range $k, $v := (.node | default dict) }}{{ $_ := set $node $k (toString $v) }}{{ end -}}
{{- $_ := set $p "cost" (merge (dict "node" $node "runner" $requests) (omit . "node")) -}}
{{- end -}}
{{- $out = append $out $p -}}
{{- end -}}
{{- toJson $out -}}
{{- end -}}
