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
