{{- define "ingress-chart.labels" -}}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/name: {{ .name }}
{{- end -}}

{{- define "ingress-chart.backend" -}}
service:
  name: {{ .name }}
  port:
    {{- toYaml .port | nindent 4 }}
{{- end -}}

{{- define "ingress-chart.web" -}}
{{- include "ingress-chart.backend" (dict "name" "web" "port" (dict "number" 80)) }}
{{- end -}}

{{- define "ingress-chart.api" -}}
{{- include "ingress-chart.backend" (dict "name" "api" "port" (dict "name" "http")) }}
{{- end -}}
