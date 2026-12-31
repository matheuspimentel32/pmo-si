package itest

import (
	"context"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/project"
)

// fixtureDetails são os detalhes sintéticos, pelo título do projeto. Os outros projetos ficam "não informado".
var fixtureDetails = map[string]project.Details{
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

// fixtureRisks são as respostas sintéticas das perguntas de risco (7.4). Os outros projetos ficam "não informado".
var fixtureRisks = map[string]project.Risk{
	"Implantação de MFA na VPN":               {"data": true, "vendor": true, "access": true},
	"Inventário de ativos em nuvem":           project.NoRisk(),
	"Política de classificação da informação": project.NoRisk(),
}

func insertRisk(ctx context.Context, tx pgx.Tx, projectID int64, r project.Risk) error {
	if len(r) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE pmo.projects SET risk_data = $2, risk_vendor = $3, risk_access = $4 WHERE id = $1`,
		projectID, r["data"], r["vendor"], r["access"])
	return err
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
