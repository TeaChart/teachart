{{- define "probe-chart.labels" -}}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/name: {{ .name }}
{{- end -}}

{{- define "probe-chart.idle" -}}
["sh", "-c", "trap 'exit 0' TERM; sleep infinity & wait"]
{{- end -}}
