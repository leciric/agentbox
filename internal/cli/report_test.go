package cli_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"agentbox/internal/api"
)

func TestReportCmd(t *testing.T) {
	var sent []api.ReportRequest
	fakeDaemon(t, func(m *http.ServeMux) {
		m.HandleFunc("POST /v1/reports/draft", func(w http.ResponseWriter, _ *http.Request) {
			reply(w, api.ReportDraft{Endpoint: "https://r.example", Install: "i1", Version: "v9", OS: "linux", Arch: "amd64", Sections: []api.ReportSection{
				{ID: "system", Title: "System", Content: "os info\n"},
				{ID: "daemon-log", Title: "Daemon log", Content: "log line"},
			}})
		})
		m.HandleFunc("POST /v1/reports", func(w http.ResponseWriter, r *http.Request) {
			var req api.ReportRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			sent = append(sent, req)
			reply(w, api.ReportSent{ID: "rep_1"})
		})
	})

	out, err := run(t, "", "report", "--show")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "goes to https://r.example", "install i1, version v9, linux/amd64", "1. system: System", "2. daemon-log: Daemon log", "log line")
	if len(sent) != 0 {
		t.Fatal("--show sent")
	}

	if _, err := run(t, "", "report"); err == nil || !strings.Contains(err.Error(), "not on a terminal") {
		t.Errorf("no message: %v", err)
	}
	if _, err := run(t, "", "report", "-m", "broke"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("no --yes: %v", err)
	}
	if _, err := run(t, "", "report", "--show", "--without", "bogus"); err == nil || !strings.Contains(err.Error(), "no such part; it has system, daemon-log") {
		t.Errorf("bad --without: %v", err)
	}

	out, err = run(t, "", "report", "-m", "broke", "-y", "--without", "daemon-log")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Sent, thank you. The report's ID is rep_1")
	if len(sent) != 1 || sent[0].Message != "broke" || len(sent[0].Sections) != 1 || sent[0].Sections[0].ID != "system" {
		t.Errorf("sent %+v", sent)
	}
}
