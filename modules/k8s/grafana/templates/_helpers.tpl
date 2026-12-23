{{- /* "true" when the Loki datasource is the Loki of this platform and that one asks for a login. */}}
{{- define "grafana.lokiBasicAuth" -}}
{{- $loki := .Values.global.datasources.loki }}
{{- if and (eq (toString $loki.basicAuth) "true") $loki.module (not .Values.grafana.datasources) }}
{{- $url := printf "http://loki-gateway.%s" $loki.module }}
{{- if or (not $loki.hostname) (eq (trimSuffix "/" $loki.hostname) $url) }}true{{ end }}
{{- end }}
{{- end }}
