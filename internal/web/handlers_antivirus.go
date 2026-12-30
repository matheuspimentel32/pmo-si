package web

import (
	"context"
	"net/http"
	"time"

	"pmo-si/internal/antivirus"
	"pmo-si/internal/project"
)

// Situação do antivírus (14.5): só leitura. O endereço é da configuração do servidor, não da tela.

const antivirusPath = "/admin/antivirus"

// oldDefinitions é a idade a partir da qual as definições pedem atenção: o normal é atualizar todo dia.
const oldDefinitions = 7 * 24 * time.Hour

// Antivirus diz se o serviço responde.
type Antivirus interface {
	Status(ctx context.Context) (antivirus.Status, error)
}

type antivirusData struct {
	State  string // active, down ou off
	Status antivirus.Status
	Old    bool // definições sem atualização recente
	Counts project.ScanCounts
}

func (s *Server) antivirus(w http.ResponseWriter, r *http.Request) {
	d := antivirusData{State: "off"}
	if s.d.Antivirus != nil {
		st, err := s.d.Antivirus.Status(r.Context())
		if err != nil {
			s.d.Logger.Error("antivirus_unavailable", "error", err.Error())
			d.State = "down"
		} else {
			d.State, d.Status, d.Old = "active", st, s.d.Now().Sub(st.Updated) > oldDefinitions
		}
	}
	if s.d.Projects != nil {
		var err error
		if d.Counts, err = s.d.Projects.ScanCounts(r.Context()); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, "admin_antivirus", "antivirus.title", d)
}

// scanText descreve a situação do arquivo de evidência; vazio quando não há arquivo.
func scanText(t func(string) string, e project.Evidence) string {
	switch state := e.ScanState(); state {
	case "":
		return ""
	case antivirus.Infected:
		return t("evidence.scan.infected") + ": " + e.Threat
	case antivirus.Unverifiable:
		return t("evidence.scan.unverifiable") + ": " + t("evidence.scan.reason."+e.Threat)
	default:
		return t("evidence.scan." + state)
	}
}
