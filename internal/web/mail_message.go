package web

import (
	"bytes"
	"html/template"

	"pmo-si/internal/mail"
	"pmo-si/internal/notify"
)

// O e-mail é um HTML simples, sem imagem, rastreio nem arquivo externo. O estilo vai em cada elemento,
// porque os programas de e-mail ignoram folha de estilo.
const mailHTML = `<!DOCTYPE html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><title>{{.Title}}</title></head>
<body style="margin:0;padding:24px;background:#f3f5f8;color:#1b2430;font-family:Segoe UI,Arial,sans-serif;font-size:16px;line-height:1.5">
<div style="max-width:600px;margin:0 auto;padding:24px;background:#ffffff;border:1px solid #d5dbe3;border-radius:8px">
<p style="margin:0 0 4px;color:#55606e;font-size:14px">{{t "app.name"}}</p>
<h1 style="margin:0 0 16px;font-size:20px">{{.Title}}</h1>
{{if .Items}}<ul style="margin:0;padding-left:20px">{{range .Items}}
<li style="margin-bottom:8px">{{t (printf "notify.event.%s" .Event)}}{{if .Count}}: {{.Count}}{{end}}{{if .ProjectID}}: {{if not .Project}}{{t "notify.restricted"}}{{else if .ActivityID}}<a href="{{$.URL}}/projetos/{{.ProjectID}}#etapas">{{.Activity}}</a> ({{.Project}}){{else}}<a href="{{$.URL}}/projetos/{{.ProjectID}}">{{.Project}}</a>{{end}}{{end}}</li>{{end}}
</ul>{{else}}<p style="margin:0">{{t "mail.test.text"}}</p>{{end}}
<p style="margin:24px 0 0;padding-top:16px;border-top:1px solid #d5dbe3;color:#55606e;font-size:14px">{{t "mail.footer"}}{{if .Items}} <a href="{{.URL}}/alertas">{{t "mail.prefs"}}</a>{{end}}</p>
</div></body></html>`

type mailData struct {
	Lang, Title, URL string
	Items            []notify.Item
}

func renderMail(d Dicts, data mailData) (string, error) {
	t, err := template.New("mail").Funcs(template.FuncMap{"t": func(k string) string { return d.T(data.Lang, k) }}).Parse(mailHTML)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	err = t.Execute(&buf, data)
	return buf.String(), err
}

// NewMailRenderer escreve os alertas com os mesmos dicionários das telas. O assunto leva só o tipo do
// alerta: o título do projeto apareceria na notificação do celular (S5 do plano F15).
func NewMailRenderer() (mail.Render, error) {
	d, err := LoadDicts()
	if err != nil {
		return nil, err
	}
	return func(m notify.Message, publicURL string) (string, string, error) {
		title := d.T(m.Lang, "notify.kind."+m.Kind)
		html, err := renderMail(d, mailData{Lang: m.Lang, Title: title, URL: publicURL, Items: m.Items})
		return d.T(m.Lang, "app.name") + ": " + title, html, err
	}, nil
}

// testMail é a mensagem de teste, no idioma de quem testa.
func testMail(d Dicts, lang, to string) (mail.Message, error) {
	title := d.T(lang, "mail.test.title")
	html, err := renderMail(d, mailData{Lang: lang, Title: title})
	return mail.Message{To: to, Subject: d.T(lang, "app.name") + ": " + title, HTML: html}, err
}
