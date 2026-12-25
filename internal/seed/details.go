package seed

import (
	"context"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/project"
)

// Details são os detalhes sintéticos, pelo título do projeto. Os outros projetos ficam "não informado".
var Details = map[string]project.Details{
	"Implantação de MFA na VPN": {
		"scope":          {Text: "Entra: acesso remoto de todas as equipes.\nFica de fora: acesso à rede do escritório."},
		"architecture":   {Text: "Concentrador de VPN em alta disponibilidade, integrado ao provedor de identidade por SAML."},
		"suppliers":      {Text: "Fornecedor da VPN e provedor de identidade."},
		"data":           {Text: "Registros de acesso com usuário, data e endereço IP. Classificação interna."},
		"authentication": {Text: "Login único com segundo fator por aplicativo. Conta de emergência guardada em cofre."},
		"audit":          {Text: "Tentativas de acesso enviadas ao SIEM."},
		"backup":         {Text: "Configuração do concentrador copiada todo dia; restauração testada a cada semestre."},
		"continuity":     {Text: "Parada aceitável de 4 horas. O segundo concentrador assume sozinho."},
		"risks":          {Text: "Pessoas sem celular compatível: entregar chave física."},
	},
	"Inventário de ativos em nuvem":           project.NotApplicable(),
	"Política de classificação da informação": project.NotApplicable(),
}

func insertDetails(ctx context.Context, tx pgx.Tx, projectID int64, d project.Details) error {
	for section, v := range d {
		if _, err := tx.Exec(ctx, `INSERT INTO pmo.project_details (project_id, section, content, not_applicable)
			VALUES ($1, $2, $3, $4)`, projectID, section, v.Text, v.NA); err != nil {
			return err
		}
	}
	return nil
}
