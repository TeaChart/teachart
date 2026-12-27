{{- define "upgrade-hooks-chart.job" -}}
apiVersion: batch/v1
kind: Job
metadata:
  name: {{ .name }}
  annotations:
    helm.sh/hook: {{ .hook }}
    helm.sh/hook-weight: {{ .weight | quote }}
    helm.sh/hook-delete-policy: before-hook-creation
spec:
  backoffLimit: 0
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: {{ .name }}
          image: {{ .root.Values.image | quote }}
          command:
            - sh
            - -euc
            - |
              trap 'exit 143' TERM
              sleep {{ .seconds | default 0 | int }} & wait $!
              {{- if .fail }}
              echo "{{ .name }} failed: {{ .failValue }} is true" >&2
              exit 1
              {{- end }}
              echo "{{ .name }} config=$CONFIG secret=$(cat /secret/message)" | tee -a /data/log
          env:
            - name: CONFIG
              valueFrom:
                configMapKeyRef:
                  name: hook-config
                  key: message
          volumeMounts:
            - name: secret
              mountPath: /secret
              readOnly: true
            - name: data
              mountPath: /data
      volumes:
        - name: secret
          secret:
            secretName: hook-secret
        - name: data
          persistentVolumeClaim:
            claimName: hook-log
{{- end -}}
