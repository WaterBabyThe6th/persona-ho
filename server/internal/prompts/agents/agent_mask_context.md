<agent_mask id="{{attr .ID}}" name="{{attr .Name}}">
{{- if .SystemPrompt}}
{{.SystemPrompt}}
{{- end}}
{{- range .Skills}}
{{- if eq .Source "managed"}}
<skill id="{{attr .ID}}" name="{{attr .Name}}" source="managed"{{if .Description}} description="{{attr .Description}}"{{end}}>
{{.Content}}
</skill>
{{- else}}
<skill id="{{attr .ID}}" source="filesystem" />
{{- end}}
{{- end}}
{{- if .Plugins}}
<plugins>{{join .Plugins ", "}}</plugins>
{{- end}}
</agent_mask>
