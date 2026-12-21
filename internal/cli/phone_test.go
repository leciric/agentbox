package cli_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

func phoneDaemon(t *testing.T, st *api.LANStatus, removed *[]string, patches *[]api.UpdateLANRequest) {
	t.Helper()
	fakeDaemon(t, func(m *http.ServeMux) {
		m.HandleFunc("GET /v1/lan", func(w http.ResponseWriter, _ *http.Request) { reply(w, st) })
		m.HandleFunc("PATCH /v1/lan", func(w http.ResponseWriter, r *http.Request) {
			var req api.UpdateLANRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			*patches = append(*patches, req)
			if req.Enabled != nil {
				st.Enabled = *req.Enabled
			}
			if req.Tunnel != nil {
				st.Tunnel.Enabled = *req.Tunnel
			}
			reply(w, st)
		})
		m.HandleFunc("POST /v1/lan/pairings", func(w http.ResponseWriter, _ *http.Request) {
			reply(w, api.LANPairing{URLs: []string{st.URLs[0], "http://10.0.0.2:7788"}, QR: []string{"101", "010", "101"}, Expires: time.Now().Add(time.Minute)})
		})
		m.HandleFunc("DELETE /v1/lan/phones/{id}", func(w http.ResponseWriter, r *http.Request) {
			*removed = append(*removed, r.PathValue("id"))
			w.WriteHeader(http.StatusNoContent)
		})
	})
}

func TestPhoneStatusStates(t *testing.T) {
	st := &api.LANStatus{}
	phoneDaemon(t, st, new([]string), new([]api.UpdateLANRequest))
	out, err := run(t, "", "phone")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Chatting from a phone is off", "agentbox phone on")

	*st = api.LANStatus{Enabled: true, Listening: true, URLs: []string{"http://192.168.1.5:7788"}, Warning: "wifi is public"}
	out, _ = run(t, "", "phone")
	mustContain(t, out, "On, at http://192.168.1.5:7788", "But: wifi is public", "Open the AgentBox app on this computer once")

	*st = api.LANStatus{Enabled: true, Error: "port in use", WebVersion: "1", Phones: []api.LANPhone{{ID: "p1", Name: "Pixel", Paired: time.Now()}}}
	out, _ = run(t, "", "phone")
	mustContain(t, out, "phones can't reach it: port in use", "ID", "Pixel", "never")
}

func TestPhoneOffListRevoke(t *testing.T) {
	seen := time.Now()
	st := &api.LANStatus{Enabled: true, Listening: true, URLs: []string{"http://h:1"}, Phones: []api.LANPhone{
		{ID: "p1", Name: "Pixel", Paired: seen, LastSeen: seen, LastAddr: "10.0.0.9"},
		{ID: "p2", Name: "iPhone", Paired: seen},
		{ID: "p3", Name: "iphone", Paired: seen},
	}}
	var removed []string
	var patches []api.UpdateLANRequest
	phoneDaemon(t, st, &removed, &patches)

	out, err := run(t, "", "phone", "list")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "LAST SEEN", "from 10.0.0.9", "iPhone")

	if _, err := run(t, "", "phone", "revoke", "nobody"); err == nil || !strings.Contains(err.Error(), `no paired phone is "nobody"`) {
		t.Errorf("revoke unknown: %v", err)
	}
	if _, err := run(t, "", "phone", "revoke", "IPHONE"); err == nil || !strings.Contains(err.Error(), "2 phones are called") {
		t.Errorf("revoke ambiguous: %v", err)
	}
	out, err = run(t, "", "phone", "revoke", "pixel")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Unpaired Pixel.")
	if _, err := run(t, "", "phone", "revoke", "p2"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(removed, ",") != "p1,p2" {
		t.Errorf("removed %v", removed)
	}

	out, err = run(t, "", "phone", "off")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Chatting from a phone is off.")
	if len(patches) != 1 || patches[0].Enabled == nil || *patches[0].Enabled {
		t.Errorf("patches %+v", patches)
	}

	st.Phones = nil
	out, _ = run(t, "", "phone", "list")
	mustContain(t, out, "No phone is paired")
}

func TestPhonePairAndOn(t *testing.T) {
	st := &api.LANStatus{Listening: true, URLs: []string{"http://h:1"}}
	var patches []api.UpdateLANRequest
	phoneDaemon(t, st, new([]string), &patches)

	out, err := run(t, "", "phone", "pair")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Scan this with your phone's camera", "Or open http://h:1 on the phone.", "On another network of this computer's: http://10.0.0.2:7788", "plain HTTP")

	out, err = run(t, "", "phone", "on", "--port", "9000")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Scan this")
	if len(patches) != 1 || patches[0].Port == nil || *patches[0].Port != 9000 || !*patches[0].Enabled {
		t.Errorf("patches %+v", patches)
	}

	st.Listening, st.URLs = false, []string{"http://h:1"}
	st.Error = "bind failed"
	if _, err := run(t, "", "phone", "on"); err == nil || !strings.Contains(err.Error(), "phones can't reach it yet") {
		t.Errorf("on while not listening: %v", err)
	}
}

func TestPhoneTunnel(t *testing.T) {
	st := &api.LANStatus{Enabled: true, Listening: true, URLs: []string{"https://x.trycloudflare.com"}}
	var patches []api.UpdateLANRequest
	phoneDaemon(t, st, new([]string), &patches)

	out, _ := run(t, "", "phone", "tunnel")
	mustContain(t, out, "The tunnel is off", "agentbox phone tunnel on")

	if _, err := run(t, "", "phone", "tunnel", "on", "--quick", "--hub"); err == nil || !strings.Contains(err.Error(), "pick one") {
		t.Errorf("two tunnels: %v", err)
	}

	st.Tunnel = api.LANTunnel{Enabled: true, State: "running", URL: "https://x.trycloudflare.com"}
	out, err := run(t, "", "phone", "tunnel", "on", "--quick")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Scan this", "Cloudflare Tunnel")

	for _, tc := range []struct {
		t    api.LANTunnel
		want string
	}{
		{api.LANTunnel{Enabled: true, State: "running", URL: "https://a", Named: true, Hostname: "chat.example.com", Origin: "http://localhost:7788"}, "your named tunnel for chat.example.com"},
		{api.LANTunnel{Enabled: true, State: "running", URL: "https://a", Mode: "hub", Hub: "myhub", Hostname: "h.example"}, "myhub's address, h.example"},
		{api.LANTunnel{Enabled: true, State: "running", URL: "https://a", Mode: "hub", Hub: "myhub"}, "myhub's address"},
		{api.LANTunnel{Enabled: true, State: "failed", Error: "no network"}, "but not up: no network"},
		{api.LANTunnel{Enabled: true, State: "weird"}, "starting"},
	} {
		st.Tunnel = tc.t
		out, _ = run(t, "", "phone", "tunnel", "status")
		mustContain(t, out, tc.want)
	}
	st.Enabled = false
	out, _ = run(t, "", "phone", "tunnel")
	mustContain(t, out, "chatting from a phone is off")

	patches = nil
	out, err = run(t, "", "phone", "tunnel", "off")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "The tunnel is off")
	if len(patches) != 1 || *patches[0].Tunnel {
		t.Errorf("patches %+v", patches)
	}
}
