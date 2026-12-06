{{/* Names, labels and the env lists shared by the chat and indexer Deployments. */}}

{{- define "chat-agent.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "chat-agent.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name (include "chat-agent.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "chat-agent.indexer" -}}
{{- printf "%s-indexer" (include "chat-agent.fullname" .) -}}
{{- end -}}

{{- define "chat-agent.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
app.kubernetes.io/name: {{ include "chat-agent.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/* Selector labels; the argument is a dict with root and component. */}}
{{- define "chat-agent.selector" -}}
app.kubernetes.io/name: {{ include "chat-agent.name" .root }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "chat-agent.serviceAccount" -}}
{{- default (include "chat-agent.fullname" .) .Values.serviceAccount.name -}}
{{- end -}}

{{- define "chat-agent.image" -}}
{{- printf "%s:%s" .Values.image.repository (default (printf "v%s" .Chart.AppVersion) .Values.image.tag) -}}
{{- end -}}

{{- define "chat-agent.tenantConfigMap" -}}
{{- default (printf "%s-tenant" (include "chat-agent.fullname" .)) .Values.tenant.existingConfigMap -}}
{{- end -}}

{{- define "chat-agent.tokenNamespace" -}}
{{- default .Release.Namespace .Values.tokenStore.namespace -}}
{{- end -}}

{{/* One secretKeyRef variable; the argument is a dict with root, name and key. */}}
{{- define "chat-agent.secretVar" -}}
{{- if not .root.Values.existingSecret -}}
{{- fail (printf "%s reads key %q of a Secret: set existingSecret" .name .key) -}}
{{- end }}
- name: {{ .name }}
  valueFrom:
    secretKeyRef: {name: {{ .root.Values.existingSecret | quote }}, key: {{ .key | quote }}}
{{- end -}}

{{/* The marketplace variables both kinds of pod need. */}}
{{- define "chat-agent.marketplaceEnv" -}}
{{- with .Values.marketplace.url }}
- {name: INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_URL, value: {{ . | quote }}}
{{- end }}
- {name: INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_REF, value: {{ .Values.marketplace.ref | quote }}}
{{- with .Values.marketplace.tokenKey }}
{{- include "chat-agent.secretVar" (dict "root" $ "name" "INTERNAL_PKG_DOMAIN_SERVICE_MARKETPLACE_LOADER_TOKEN" "key" .) }}
{{- end }}
{{- end -}}

{{/* Extra variables; the argument is a dict with root, env and secretEnv. */}}
{{- define "chat-agent.extraEnv" -}}
{{- range $name, $value := .env }}
- {name: {{ $name }}, value: {{ $value | toString | quote }}}
{{- end }}
{{- range $name, $key := .secretEnv }}
{{- include "chat-agent.secretVar" (dict "root" $.root "name" $name "key" $key) }}
{{- end }}
{{- end -}}
