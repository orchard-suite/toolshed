{{- define "toolshed.labels" -}}
app.kubernetes.io/name: toolshed
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
{{- define "toolshed.image" -}}
{{ .Values.image.repository }}:{{ default .Chart.AppVersion .Values.image.tag }}
{{- end -}}
