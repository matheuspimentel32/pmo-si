package settings

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestEncodeSIEM(t *testing.T) {
	e := siemEvent{ID: 7, Time: time.Date(2026, 12, 21, 10, 0, 0, 0, time.FixedZone("", -3*3600)), Type: "auth.login_failed", Result: "failure", ActorID: 3,
		Severity: "warning", SourceIP: "10.0.0.9", Method: "POST", Path: "/login", UserAgent: `x"] <1>`,
		Detail: map[string]string{"re\"ason": `a"b]c\d` + "\n<1>forjado"}}
	got, err := encodeSIEM(e, FormatSyslog)
	want := `<108>1 2026-12-21T13:00:00.000Z - pmo-si - auth.login_failed [pmo@32473 id="7" result="failure" actor_id="3" break_glass="false" source_ip="10.0.0.9" http_method="POST" path="/login" user_agent="x\"\] <1>" d_re_ason="a\"b\]c\\d <1>forjado"]`
	if err != nil || got != want {
		t.Errorf("syslog:\n%s\n%s", got, want)
	}
	if strings.Contains(got, "\n") {
		t.Error("quebra de linha permitiria forjar uma mensagem")
	}
	got, err = encodeSIEM(e, FormatJSON)
	var back siemEvent
	if err != nil || json.Unmarshal([]byte(got), &back) != nil || back.ID != 7 || back.Detail["re\"ason"] != e.Detail["re\"ason"] {
		t.Errorf("json: %s", got)
	}
}

func TestSIEMValid(t *testing.T) {
	if (SIEM{Enabled: true, Format: FormatJSON}).Valid() || !(SIEM{Format: FormatJSON}).Valid() || (SIEM{Format: "xml"}).Valid() ||
		(SIEM{Format: FormatJSON, Categories: []string{"x"}}).Valid() {
		t.Error("regras do SIEM")
	}
}
