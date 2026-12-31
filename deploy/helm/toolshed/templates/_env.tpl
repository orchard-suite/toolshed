{{- define "toolshed.env" -}}
- {name: PUBLIC_URL, value: {{ .Values.publicUrl | quote }}}
- {name: LOG_LEVEL, value: {{ .Values.logLevel | quote }}}
{{- if .Values.clientAddressHeader }}
- {name: CLIENT_ADDRESS_HEADER, value: {{ .Values.clientAddressHeader | quote }}}
{{- end }}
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
{{- if .Values.ask.url }}
- {name: TOOLSHED_ASK_URL, value: {{ .Values.ask.url | quote }}}
- {name: TOOLSHED_ASK_WEB, value: {{ .Values.ask.web | quote }}}
- {name: TOOLSHED_ASK_ACTION, value: {{ .Values.ask.action | quote }}}
- name: TOOLSHED_ASK_TOKEN
  valueFrom: {secretKeyRef: {name: {{ required "ask.secret names the Secret with TOOLSHED_ASK_TOKEN" .Values.ask.secret }}, key: TOOLSHED_ASK_TOKEN}}
{{- end }}
{{- if .Values.list.ref }}
- {name: TOOLSHED_LIST, value: {{ .Values.list.ref | quote }}}
{{- if .Values.list.pullSecret }}
- {name: DOCKER_CONFIG, value: /etc/toolshed/registry}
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
