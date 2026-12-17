package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEntraConfig(t *testing.T) {
	const tenant = "11111111-2222-3333-4444-555555555555"
	set := func(tenantID, client, secret, secretFile string) {
		t.Setenv("AGENTBOX_HUB_ENTRA_TENANT", tenantID)
		t.Setenv("AGENTBOX_HUB_ENTRA_CLIENT_ID", client)
		t.Setenv("AGENTBOX_HUB_ENTRA_CLIENT_SECRET", secret)
		t.Setenv("AGENTBOX_HUB_ENTRA_CLIENT_SECRET_FILE", secretFile)
	}

	set("", "", "", "")
	if e, err := entraConfig(); e != nil || err != nil {
		t.Fatalf("unset: %v, %v", e, err)
	}

	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte("from-a-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	set(tenant, "client", "", file)
	e, err := entraConfig()
	if err != nil || e == nil || e.ClientSecret != "from-a-file" || e.ClientID != "client" || e.TenantID != tenant {
		t.Fatalf("from a file: %+v, %v", e, err)
	}

	for name, vars := range map[string][4]string{
		"no tenant":     {"", "client", "secret", ""},
		"no client":     {tenant, "", "secret", ""},
		"no secret":     {tenant, "client", "", ""},
		"common tenant": {"common", "client", "secret", ""},
	} {
		set(vars[0], vars[1], vars[2], vars[3])
		if _, err := entraConfig(); err == nil || !strings.Contains(err.Error(), "AGENTBOX_HUB_ENTRA_") && !strings.Contains(err.Error(), "tenant") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
