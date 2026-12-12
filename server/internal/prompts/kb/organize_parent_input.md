{{if eq .Language "English"}}# New topics
{{range .New}}- {{.Slug}}: {{.Name}}{{with .Note}} ({{.}}){{end}}
{{range .Points}}    · {{.}}
{{end}}{{end}}
# Existing topics
{{range .Parents}}- {{.Slug}}: {{.Name}}{{with .Note}} ({{.}}){{end}} · {{.Children}} topics under it
{{end}}{{else if eq .Language "日本語"}}# 新しいトピック
{{range .New}}- {{.Slug}}：{{.Name}}{{with .Note}}（{{.}}）{{end}}
{{range .Points}}    · {{.}}
{{end}}{{end}}
# 既存のトピック
{{range .Parents}}- {{.Slug}}：{{.Name}}{{with .Note}}（{{.}}）{{end}} · 下に {{.Children}} 個
{{end}}{{else}}# 新主题
{{range .New}}- {{.Slug}}：{{.Name}}{{with .Note}}（{{.}}）{{end}}
{{range .Points}}    · {{.}}
{{end}}{{end}}
# 已有主题
{{range .Parents}}- {{.Slug}}：{{.Name}}{{with .Note}}（{{.}}）{{end}} · 下面已有 {{.Children}} 个主题
{{end}}{{end}}
