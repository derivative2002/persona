{{if eq .Language "English"}}{{range .Topics}}# Topic {{.Slug}}: {{.Name}}{{with .Note}} ({{.}}){{end}}
## Subtopics
{{range .Nodes}}[{{.N}}] {{.Path}} · {{.Points}} points{{if .Folded}} (+{{.Folded}} subtopics, {{.FoldedPoints}} points, not listed){{end}}
{{range .Samples}}    · {{.}}
{{end}}{{end}}## New points at the root
{{range .New}}- {{.ID}} [{{.Kind}}] {{.Text}}
{{end}}
{{end}}{{else if eq .Language "日本語"}}{{range .Topics}}# トピック {{.Slug}}：{{.Name}}{{with .Note}}（{{.}}）{{end}}
## サブトピック
{{range .Nodes}}[{{.N}}] {{.Path}} · {{.Points}} 件{{if .Folded}}（ほかにサブトピック {{.Folded}} 個・{{.FoldedPoints}} 件は省略）{{end}}
{{range .Samples}}    · {{.}}
{{end}}{{end}}## トピック直下の新しい知識点
{{range .New}}- {{.ID}} [{{.Kind}}] {{.Text}}
{{end}}
{{end}}{{else}}{{range .Topics}}# 主题 {{.Slug}}：{{.Name}}{{with .Note}}（{{.}}）{{end}}
## 子主题
{{range .Nodes}}[{{.N}}] {{.Path}} · {{.Points}} 点{{if .Folded}}（另有 {{.Folded}} 个子主题、{{.FoldedPoints}} 点未列出）{{end}}
{{range .Samples}}    · {{.}}
{{end}}{{end}}## 挂在主题根上的新点
{{range .New}}- {{.ID}} [{{.Kind}}] {{.Text}}
{{end}}
{{end}}{{end}}
