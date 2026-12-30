{{- define "toolshed.env" -}}
- {name: PUBLIC_URL, value: {{ .Values.publicUrl | quote }}}
- {name: LOG_LEVEL, value: {{ .Values.logLevel | quote }}}
- {name: DATABASE_AUTH, value: {{ .Values.database.auth | quote }}}
- name: DATABASE_URL
  valueFrom: {secretKeyRef: {name: {{ required "database.existingSecret names the Secret with DATABASE_URL" .Values.database.existingSecret }}, key: DATABASE_URL}}
{{- if .Values.tokensSecret }}
- name: TOOLSHED_TOKENS
  valueFrom: {secretKeyRef: {name: {{ .Values.tokensSecret }}, key: TOOLSHED_TOKENS}}
{{- end }}
{{- if .Values.shedConfigMap }}
- {name: TOOLSHED_SHED_FILE, value: /etc/toolshed/shed/shed.yaml}
{{- end }}
{{- if .Values.repo.address }}
- {name: TOOLSHED_REPO, value: {{ .Values.repo.address | quote }}}
- {name: TOOLSHED_REPO_BRANCH, value: {{ .Values.repo.branch | quote }}}
- {name: TOOLSHED_REPO_PATH, value: {{ .Values.repo.path | quote }}}
{{- range list "TOOLSHED_REPO_TOKEN" "TOOLSHED_REPO_APP_ID" "TOOLSHED_REPO_APP_INSTALLATION" "TOOLSHED_REPO_APP_KEY" }}
- name: {{ . }}
  valueFrom: {secretKeyRef: {name: {{ required "repo.secret names the Secret Toolshed signs in to the repository with" $.Values.repo.secret }}, key: {{ . }}, optional: true}}
{{- end }}
{{- end }}
{{- if .Values.device.caConfigMap }}
- {name: DEVICE_CA_FILE, value: /etc/toolshed/device/ca.pem}
- {name: DEVICE_ID_FROM, value: {{ .Values.device.idFrom | quote }}}
- {name: DEVICE_PERSON_FROM, value: {{ .Values.device.personFrom | quote }}}
- {name: TOOLSHED_REPORT_EVERY_MINUTES, value: {{ .Values.device.reportEveryMinutes | quote }}}
{{- end }}
{{- if .Values.otel.endpoint }}
- {name: OTEL_EXPORTER_OTLP_ENDPOINT, value: {{ .Values.otel.endpoint | quote }}}
{{- end }}
{{- end -}}
