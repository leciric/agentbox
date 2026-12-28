package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/connect"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// connectComputers are two daemons signed in to one stand-in AgentBox Connect
// account, each reaching the other's tunnel: desk, whose lead directs agents,
// and laptop ("Laptop" on the account), which runs them. Desk is "mA" on the
// account and laptop "mB".
type connectPair struct {
	desk, laptop testDaemon
	lead         *api.Client // desk's hello-stack lead
	off          *atomic.Bool
	laptopOrigin string // laptop's tunnel listener
	fl           *fakeConnect
}

// reachEachOther has from reach to's Connect tunnel as the account's
// computer toID, named toName: the service lists it, and bootstraps a
// session for from by asking to mint one, as it does.
func reachEachOther(t *testing.T, from testDaemon, ffrom *fakeConnect, fromID, fromName string, toOrigin string, fto *fakeConnect, toID, toName string, off *atomic.Bool) {
	ffrom.other = func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "AgentBox-Machine ")
		var p map[string]any
		if err := connect.Verify(auth, connect.TypMachineAuth, ffrom.machine, &p); err != nil {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/machine/machines":
			_ = json.NewEncoder(w).Encode(map[string]any{"machines": []connect.Peer{{ID: toID, Name: toName, Hostname: connectHost, URL: "https://" + connectHost, LastSeenAt: time.Now().Unix()}}})
		case "POST /v1/machine/machines/" + toID + "/bootstrap":
			proof, err := connect.VerifyDPoP(r.Header.Get("DPoP"), http.MethodPost, ffrom.srv.URL+r.URL.Path, time.Now(), &connect.Nonces{})
			if err != nil {
				w.WriteHeader(401)
				return
			}
			if off != nil && off.Load() {
				w.WriteHeader(502)
				_, _ = io.WriteString(w, `{"error":"machine_unreachable"}`)
				return
			}
			dev := connect.Device{ID: connectMachineDevice + fromID, Name: fromName, JKT: proof.JKT}
			msg, _ := connect.TestRelay(fto.key, fto.link(), "mint", &dev, time.Now())
			resp, body, err := connectSend(toOrigin, "/connect/relay", msg, nil)
			if err != nil {
				w.WriteHeader(502)
				return
			}
			var reply connect.Reply
			if resp.StatusCode != 200 || connect.Verify(body, connect.TypReply, fto.machine, &reply) != nil {
				w.WriteHeader(502)
				return
			}
			_ = json.NewEncoder(w).Encode(connect.Bootstrap{Credential: reply.Credential, ExpiresAt: reply.ExpiresAt, RedeemURL: "https://" + connectHost + "/connect/redeem"})
		default:
			http.NotFound(w, r)
		}
	}
	target, _ := url.Parse(toOrigin)
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, connectHost+":") {
			if off != nil && off.Load() {
				return nil, errors.New("connection refused")
			}
			addr = target.Host
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}}
	httpsToHTTP(c, connectHost)
	from.srv.connect.mu.Lock()
	from.srv.connect.http = c
	from.srv.connect.mu.Unlock()
}

// readyTwoAgentsIncus is readyOneAgentIncus with agent-02 running too: the
// lead's create and the app's.
var readyTwoAgentsIncus = strings.Replace(readyOneAgentIncus, `}}}}]'`,
	`}}}}, {"name": "ab-hello-stack-agent-02", "status": "Running", "state": {"network": {"eth0": {"addresses": [{"family": "inet", "address": "10.1.2.4"}]}}}}]'`, 1)

func startConnectPair(t *testing.T) connectPair {
	t.Helper()
	ctx := context.Background()
	laptop, fl, originLaptop, _ := linkedDaemonOn(t, readyTwoAgentsIncus)
	desk, fd, originDesk, _ := linkedDaemon(t)
	off := new(atomic.Bool)
	reachEachOther(t, desk, fd, "mA", "Desk", originLaptop, fl, "mB", "Laptop", off)
	reachEachOther(t, laptop, fl, "mB", "Laptop", originDesk, fd, "mA", "Desk", nil)

	laptop.srv.chat.Launch = (&hangTool{}).launch
	if err := (credentials.Store{Dir: laptop.paths.Credentials()}).SaveClaudeToken("default", "sk-ant-oat01-laptop"); err != nil {
		t.Fatal(err)
	}
	repo := desk.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", helloStackRepo)
	if _, err := desk.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	return connectPair{desk: desk, laptop: laptop, lead: api.NewClient(desk.srv.leadSocketPath("hello-stack")), off: off,
		laptopOrigin: originLaptop, fl: fl}
}

// Whoever needs a computer at the same moment, the lead and a sync say, gets
// one session with it between them.
func TestOpeningAConnectComputerAtOnce(t *testing.T) {
	t.Parallel()
	m := startConnectPair(t)
	ctx := context.Background()
	for round := range 5 {
		if err := m.desk.srv.saveConnectPeers(ctx, map[string]connectPeer{}); err != nil {
			t.Fatal(err)
		}
		var tokens [6]string
		var wg sync.WaitGroup
		for i := range tokens {
			wg.Go(func() {
				open, err := m.desk.srv.openConnectPeer(ctx, "mB")
				if err != nil {
					t.Errorf("round %d: %v", round, err)
				}
				tokens[i] = open.Token
			})
		}
		wg.Wait()
		for _, tok := range tokens {
			if tok == "" || tok != tokens[0] {
				t.Errorf("round %d: more than one session: %q", round, tokens)
				break
			}
		}
	}
}

// TestLeadDirectsAgentsOnAConnectComputer is desk's lead making and directing
// an agent on laptop, another computer of its AgentBox Connect account, over
// desk's Connect session with it: laptop must have the project already, the
// agent runs there, and its notices come back to desk over laptop's session
// with desk.
func TestLeadDirectsAgentsOnAConnectComputer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := startConnectPair(t)

	machines, err := m.lead.ProjectMachines(ctx)
	if err != nil || len(machines) != 1 || machines[0].Name != "Laptop" || machines[0].From != api.MachineFromConnect || !machines[0].Online || machines[0].HasProject {
		t.Fatalf("machines = %+v, %v; want Laptop from Connect, on, without the project", machines, err)
	}

	t.Run("a computer without the project says so, and nothing is cloned", func(t *testing.T) {
		_, err := m.lead.OnMachine("Laptop").CreateProjectAgent(ctx, api.CreateAgentRequest{Title: "Reminders", Task: "add it"})
		if err == nil || !strings.Contains(err.Error(), "Laptop: it has no project cloned from https://github.com/acme/hello-stack") || !strings.Contains(err.Error(), "add the project on it first") {
			t.Fatalf("create on a computer without the project: %v", err)
		}
		if projects, _ := m.laptop.client.Projects(ctx); len(projects) != 0 {
			t.Errorf("laptop has %+v", projects)
		}
	})

	t.Run("the app lists the machines with why it can't make agents there", func(t *testing.T) {
		got, err := m.desk.client.Machines(ctx, "hello-stack")
		if err != nil || len(got) != 1 || got[0].ID != "connect:mB" || !got[0].Online || !strings.Contains(got[0].State, "doesn't have this project") {
			t.Fatalf("GET machines = %+v, %v", got, err)
		}
	})

	repo := m.laptop.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", "git@github.com:acme/hello-stack.git")
	if _, err := m.laptop.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	if machines, err := m.lead.ProjectMachines(ctx); err != nil || len(machines) != 1 || !machines[0].HasProject || machines[0].Project != "hello-stack" {
		t.Fatalf("machines with the project there = %+v, %v", machines, err)
	}

	job, err := m.lead.OnMachine("Laptop").CreateProjectAgent(ctx, api.CreateAgentRequest{Title: "Reminders", Task: "add it", Branch: "reminders"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.laptop.client.FollowJobLog(ctx, job.ID, io.Discard); err != nil {
		t.Fatal(err)
	}
	if j, err := m.laptop.client.Job(ctx, job.ID); err != nil || j.Status != api.JobSucceeded {
		t.Fatalf("the job on laptop = %+v, %v", j, err)
	}
	origin, err := m.laptop.srv.store.PeerAgent(ctx, "hello-stack", "agent-01")
	if err != nil || origin.OriginID != "connect:mA" || origin.OriginName != "Desk" || origin.OriginProject != "hello-stack" {
		t.Fatalf("laptop's record of who made agent-01 = %+v, %v", origin, err)
	}

	remoteAgent := func() api.RemoteAgent {
		fleet, err := m.desk.client.Fleet(ctx, "hello-stack")
		if err != nil {
			return api.RemoteAgent{}
		}
		for _, r := range fleet.Remote {
			if r.Name == "agent-01" {
				return r
			}
		}
		return api.RemoteAgent{}
	}
	waitFor(t, "desk to hear agent-01 started on Laptop", func() bool {
		r := remoteAgent()
		return r.Name == "agent-01" && r.Machine == "Laptop" && r.MachineID == "connect:mB" && r.Status == state.RemoteWorking
	})

	fleet, err := m.lead.OnMachine("Laptop").ProjectFleet(ctx)
	if err != nil || len(fleet.Agents) != 1 || fleet.Agents[0].Name != "agent-01" {
		t.Errorf("list_agents on Laptop = %+v, %v", fleet, err)
	}
	if _, err := m.lead.OnMachine("Laptop").AgentChat(ctx, "agent-01"); err != nil {
		t.Errorf("read_agent agent-01@Laptop: %v", err)
	}
	if _, err := m.lead.OnMachine("Laptop").TellAgent(ctx, "agent-01", "Use the existing date picker."); err != nil {
		t.Errorf("tell_agent agent-01@Laptop: %v", err)
	}

	t.Run("the app's create runs on a machine it names", func(t *testing.T) {
		job, err := m.desk.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Machine: "connect:mB", Title: "Settings", Task: "add it"})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.laptop.client.FollowJobLog(ctx, job.ID, io.Discard); err != nil {
			t.Fatal(err)
		}
		if o, err := m.laptop.srv.store.PeerAgent(ctx, "hello-stack", "agent-02"); err != nil || o.OriginID != "connect:mA" {
			t.Fatalf("laptop's record of who made agent-02 = %+v, %v", o, err)
		}
		waitFor(t, "desk to hear agent-02 started on Laptop", func() bool {
			fleet, err := m.desk.client.Fleet(ctx, "hello-stack")
			if err != nil {
				return false
			}
			for _, r := range fleet.Remote {
				if r.Name == "agent-02" && r.MachineID == "connect:mB" {
					return true
				}
			}
			return false
		})
		if got, err := m.desk.client.Machines(ctx, "hello-stack"); err != nil || len(got) != 1 || got[0].State != "reachable, has this project as hello-stack" {
			t.Errorf("GET machines with the project = %+v, %v", got, err)
		}
	})

	t.Run("its finish comes back to the lead that made it", func(t *testing.T) {
		a, _ := m.laptop.srv.store.Agent(ctx, "hello-stack", "agent-01")
		m.laptop.srv.tellLeadAbout(ctx, a, "agent-01 finished.", chat.NoticeOptions{}, peerEvent{Status: state.RemoteDone, Summary: "Opened #12", PRURL: "https://github.com/acme/hello-stack/pull/12"})
		waitFor(t, "desk to hear agent-01 finished", func() bool {
			r := remoteAgent()
			return r.Status == state.RemoteDone && r.PRURL == "https://github.com/acme/hello-stack/pull/12"
		})
	})

	t.Run("only create, tell, read, retire and list reach it", func(t *testing.T) {
		_, err := m.lead.OnMachine("Laptop").RunInAgent(ctx, "agent-01", api.LeadRunRequest{Command: "true"})
		if err == nil || !strings.Contains(err.Error(), "can't be sent to Laptop") {
			t.Errorf("run_in_agent on Laptop: %v", err)
		}
		if _, err := m.lead.OnMachine("Laptop").ProjectNotes(ctx); err == nil {
			t.Error("notes reached Laptop")
		}
	})

	t.Run("a phone's session can't direct agents", func(t *testing.T) {
		dev := connect.NewTestDevice()
		reply := mint(t, m.fl, m.laptop, m.laptopOrigin, dev)
		resp, body := redeem(t, m.laptopOrigin, dev, reply.Credential)
		var sess api.LANSession
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &sess) != nil || sess.Token == "" {
			t.Fatalf("the phone's session: %d %s", resp.StatusCode, body)
		}
		for _, bearer := range []bool{true, false} {
			req, _ := http.NewRequest(http.MethodGet, m.laptopOrigin+"/lan/peer/lead/v1/project/agents", nil)
			req.Host = connectHost
			req.Header.Set("Cf-Connecting-IP", "203.0.113.9")
			req.Header.Set(headerPeerRepo, helloStackRepo)
			if bearer {
				req.Header.Set("Authorization", "Bearer "+sess.Token)
			} else {
				req.AddCookie(&http.Cookie{Name: lanCookie, Value: sess.Token})
			}
			got, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(got.Body)
			_ = got.Body.Close()
			if got.StatusCode != http.StatusForbidden || !strings.Contains(string(b), "only another computer") {
				t.Errorf("a phone listing agents (bearer %v): %d %s", bearer, got.StatusCode, b)
			}
		}
	})

	t.Run("a session from before computers' sessions said so is replaced", func(t *testing.T) {
		peers := m.desk.srv.connectPeers(ctx)
		cur := peers["mB"]
		was, err := m.laptop.srv.store.PhoneByToken(ctx, cur.Token)
		if err != nil {
			t.Fatal(err)
		}
		old, token, err := m.laptop.srv.store.AddConnectPhone(ctx, "Desk", was.ConnectKey, "")
		if err != nil {
			t.Fatal(err)
		}
		peers["mB"] = connectPeer{Origin: cur.Origin, Token: token}
		if err := m.desk.srv.saveConnectPeers(ctx, peers); err != nil {
			t.Fatal(err)
		}
		// By several at once: one replaces it under the others.
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				if _, err := m.lead.OnMachine("Laptop").ProjectFleet(ctx); err != nil {
					t.Errorf("list_agents with an old session: %v", err)
				}
			})
		}
		wg.Wait()
		if _, err := m.laptop.srv.store.PhoneByToken(ctx, token); !errors.Is(err, state.ErrNotFound) {
			t.Errorf("the old session is still on laptop: %+v %v", old, err)
		}
		if now := m.desk.srv.connectPeers(ctx)["mB"]; now.Token == token || now.Token == "" {
			t.Errorf("desk kept the old session: %+v", now)
		}
	})

	t.Run("retire", func(t *testing.T) {
		res, err := m.lead.OnMachine("Laptop").RetireProject(ctx, api.RetireRequest{How: api.RetireStop, Agents: []string{"agent-01"}, Force: true})
		if err != nil || len(res.Retired) != 1 {
			t.Fatalf("retire_agent agent-01@Laptop = %+v, %v", res, err)
		}
	})

	t.Run("a computer that is off says so, and nothing is made", func(t *testing.T) {
		m.off.Store(true)
		defer m.off.Store(false)
		before, _ := m.laptop.client.Agents(ctx, "hello-stack")
		start := time.Now()
		_, err := m.lead.OnMachine("Laptop").CreateProjectAgent(ctx, api.CreateAgentRequest{Title: "Offline", Task: "nothing"})
		if err == nil || !strings.Contains(err.Error(), "Laptop is off") || !strings.Contains(err.Error(), "nothing was sent") {
			t.Errorf("create on a computer that is off: %v", err)
		}
		if time.Since(start) > 15*time.Second {
			t.Errorf("took %s to say so", time.Since(start))
		}
		if after, _ := m.laptop.client.Agents(ctx, "hello-stack"); len(after) != len(before) {
			t.Errorf("laptop has %d agents, had %d", len(after), len(before))
		}
		machines, err := m.lead.ProjectMachines(ctx)
		if err != nil || len(machines) != 1 || machines[0].Online || !strings.Contains(machines[0].Error, "off") {
			t.Errorf("machines with Laptop off = %+v, %v", machines, err)
		}
	})

	t.Run("a computer that isn't on the account", func(t *testing.T) {
		_, err := m.lead.OnMachine("nope").ProjectFleet(ctx)
		if err == nil || !strings.Contains(err.Error(), `no computer is called "nope"`) || !strings.Contains(err.Error(), "Laptop") {
			t.Errorf("list_agents on nope: %v", err)
		}
	})
}
