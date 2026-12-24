{{- define "namespaces-chart.idle" -}}
- sh
- -euc
- |
  trap 'exit 0' TERM
  sleep infinity & wait
{{- end }}

{{- define "namespaces-chart.inputs" -}}
env:
  - name: SETTINGS
    valueFrom:
      configMapKeyRef:
        name: settings
        key: message
  - name: TOKEN
    valueFrom:
      secretKeyRef:
        name: token
        key: message
volumeMounts:
  - name: settings
    mountPath: /settings
    readOnly: true
  - name: token
    mountPath: /token
    readOnly: true
{{- end }}

{{- define "namespaces-chart.volumes" -}}
- name: settings
  configMap:
    name: settings
- name: token
  secret:
    secretName: token
{{- end }}
