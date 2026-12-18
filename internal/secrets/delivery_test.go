package secrets_test

import (
	"context"
	"strings"
	"testing"

	"agentbox/internal/secrets"
)

// A new secret of a known name starts mapped to its service; any other starts
// delivered to no agent. Setting the value again keeps what the user chose.
func TestDeliveryDefaultsAndIsKept(t *testing.T) {
	s, _, _ := store(t)
	ctx := context.Background()
	openai, err := s.Set(ctx, "pawly", "", "OPENAI_API_KEY", "sk-1")
	if err != nil {
		t.Fatal(err)
	}
	if d := openai.Delivery; d.Host != "api.openai.com" || d.Header != "Authorization" || d.Prefix != "Bearer " || d.Env {
		t.Errorf("OPENAI_API_KEY starts as %+v", d)
	}
	other, err := s.Set(ctx, "pawly", "", "SOME_TOKEN", "t")
	if err != nil {
		t.Fatal(err)
	}
	if other.Delivery.Delivered() {
		t.Errorf("an unknown name starts delivered: %+v", other.Delivery)
	}
	if _, err := s.SetDelivery(ctx, "pawly", "", "SOME_TOKEN", secrets.Delivery{Env: true}); err != nil {
		t.Fatal(err)
	}
	again, err := s.Set(ctx, "pawly", "", "SOME_TOKEN", "t2")
	if err != nil {
		t.Fatal(err)
	}
	if !again.Delivery.Env {
		t.Error("setting the value again lost the opt-in")
	}
	values, err := s.ForAgent(ctx, "pawly", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 2 || values[1].Name != "SOME_TOKEN" || values[1].Value != "t2" || !values[1].Delivery.Env {
		t.Errorf("ForAgent = %+v", values)
	}
	delivered, err := s.DeliveredForAgent(ctx, "pawly", "agent-01")
	if err != nil || len(delivered) != 2 {
		t.Errorf("DeliveredForAgent = %+v, %v", delivered, err)
	}
	if _, err := s.SetDelivery(ctx, "pawly", "", "SOME_TOKEN", secrets.Delivery{}); err != nil {
		t.Fatal(err)
	}
	if delivered, _ := s.DeliveredForAgent(ctx, "pawly", "agent-01"); len(delivered) != 1 || delivered[0].Name != "OPENAI_API_KEY" {
		t.Errorf("a secret delivered neither way is listed for the agent: %+v", delivered)
	}
}

func TestSetDeliveryValidates(t *testing.T) {
	s, _, _ := store(t)
	ctx := context.Background()
	if _, err := s.Set(ctx, "pawly", "", "MULTILINE", "line one\nline two"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetDelivery(ctx, "pawly", "", "MULTILINE", secrets.Delivery{Host: "api.example.com", Header: "Authorization"}); err == nil || strings.Contains(err.Error(), "line one") {
		t.Errorf("a value with a line break was mapped to a header, or the error shows it: %v", err)
	}
	for _, bad := range []secrets.Delivery{
		{Host: "api.example.com"},
		{Host: "api.example.com:8443", Header: "Authorization"},
		{Host: "10.0.0.1", Header: "Authorization"},
		{Host: "localhost", Header: "Authorization"},
		{Host: "api.example.com", Header: "Host"},
		{Host: "api.example.com", Header: "Bad Header"},
		{Host: "api.example.com", Header: "Authorization", Prefix: "Bearer\r\n"},
	} {
		if err := secrets.ValidateDelivery(secrets.Normalize(bad)); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	got := secrets.Normalize(secrets.Delivery{Host: " HTTPS://API.Example.com/v1/ ", Header: " x-api-key "})
	if got.Host != "api.example.com" || got.Header != "x-api-key" || secrets.ValidateDelivery(got) != nil {
		t.Errorf("Normalize = %+v", got)
	}
	if _, err := s.SetDelivery(ctx, "pawly", "", "NOT_THERE", secrets.Delivery{Env: true}); err == nil {
		t.Error("a secret that isn't stored got a delivery")
	}
}

// What the machine's file holds: the value of an opted-in secret, a stand-in
// for a mapped one, and nothing of one delivered neither way.
func TestEnvFileDelivery(t *testing.T) {
	file := secrets.EnvFile([]secrets.Value{
		{Name: "MAPPED", Value: "mapped-value", Delivery: secrets.Delivery{Host: "api.example.com", Header: "x"}},
		{Name: "HIDDEN", Value: "hidden-value"},
		{Name: "OPTED", Value: "opted-value", Delivery: secrets.Delivery{Env: true}},
	}, "/ca.crt")
	for _, absent := range []string{"mapped-value", "hidden-value", "HIDDEN"} {
		if strings.Contains(file, absent) {
			t.Errorf("the file holds %q:\n%s", absent, file)
		}
	}
	for _, want := range []string{"export MAPPED=" + secrets.Placeholder + "\n", "export OPTED='opted-value'\n", "export NODE_EXTRA_CA_CERTS='/ca.crt'\n"} {
		if !strings.Contains(file, want) {
			t.Errorf("the file lacks %q:\n%s", want, file)
		}
	}
	if strings.Contains(secrets.EnvFile([]secrets.Value{{Name: "OPTED", Value: "v", Delivery: secrets.Delivery{Env: true}}}, "/ca.crt"), "NODE_EXTRA_CA_CERTS") {
		t.Error("the CA variables are set with nothing proxied")
	}
}
