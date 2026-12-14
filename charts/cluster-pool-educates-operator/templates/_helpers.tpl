{{/*
The chart's name, overridable.
*/}}
{{- define "cluster-pool-educates-operator.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "cluster-pool-educates-operator.fullname" -}}
{{- default .Chart.Name .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Common labels. The selector labels carry no version, so an upgrade does not
orphan the previous ReplicaSet.
*/}}
{{- define "cluster-pool-educates-operator.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "cluster-pool-educates-operator.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "cluster-pool-educates-operator.selectorLabels" -}}
app.kubernetes.io/name: {{ include "cluster-pool-educates-operator.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
The operator image's tag: the value when set, else the chart's appVersion.
*/}}
{{- define "cluster-pool-educates-operator.image.tag" -}}
{{- default .Chart.AppVersion .Values.image.tag -}}
{{- end -}}

{{/*
The pull policy: the value when set, else Always for a tag that moves, so a
rebuilt image is picked up: latest, which each release moves, and main,
which each push to main moves. IfNotPresent for any other tag.
*/}}
{{- define "cluster-pool-educates-operator.image.pullPolicy" -}}
{{- if .Values.image.pullPolicy -}}
{{- .Values.image.pullPolicy -}}
{{- else if has (include "cluster-pool-educates-operator.image.tag" .) (list "latest" "main") -}}
Always
{{- else -}}
IfNotPresent
{{- end -}}
{{- end -}}

{{/*
The cluster pods' namespace, which must be set and differ from the release's
namespace.
*/}}
{{- define "cluster-pool-educates-operator.clusterPodNamespace" -}}
{{- $namespace := required "clusterPods.namespace must name the cluster pods' namespace" .Values.clusterPods.namespace -}}
{{- if eq $namespace .Release.Namespace -}}
{{- fail (printf "clusterPods.namespace must differ from the release's namespace, %s: the cluster pods are privileged and run apart from the operator" .Release.Namespace) -}}
{{- end -}}
{{- $namespace -}}
{{- end -}}
