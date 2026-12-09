package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unsetEnv makes the variable absent for this test and restores it afterwards.
func unsetEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestLoadRejectsBatchAboveWBLimit(t *testing.T) {
	unsetEnv(t, "REQUESTS_PER_SECOND")
	t.Setenv("WB_TOKEN", "tok")
	t.Setenv("WB_WAREHOUSE_ID", "42")
	t.Setenv("BATCH_SIZE", "1001")
	_, err := Load(filepath.Join(t.TempDir(), "none.env"))
	if err == nil || !strings.Contains(err.Error(), "BATCH_SIZE") {
		t.Fatalf("err = %v, want BATCH_SIZE limit error", err)
	}
}

func TestLoadDefaults(t *testing.T) {
	unsetEnv(t, "BATCH_SIZE", "REQUESTS_PER_SECOND", "WORKERS")
	t.Setenv("WB_TOKEN", "tok")
	t.Setenv("WB_WAREHOUSE_ID", "42")
	c, err := Load(filepath.Join(t.TempDir(), "none.env"))
	if err != nil {
		t.Fatal(err)
	}
	if c.BatchSize != 1000 || c.RequestsPerSecond != 0.25 || c.Workers != 20 {
		t.Fatalf("defaults: batch=%d rps=%v workers=%d", c.BatchSize, c.RequestsPerSecond, c.Workers)
	}
}

// Values already in the environment win over the .env file.
func TestDotEnvDoesNotOverrideEnvironment(t *testing.T) {
	unsetEnv(t, "WB_WAREHOUSE_ID", "BATCH_SIZE", "REQUESTS_PER_SECOND")
	t.Setenv("WB_TOKEN", "from-env")
	envFile := filepath.Join(t.TempDir(), ".env")
	body := "WB_TOKEN=from-file\nWB_WAREHOUSE_ID=77\n# comment\n"
	if err := os.WriteFile(envFile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if c.Token != "from-env" {
		t.Fatalf("token = %q, want the environment value", c.Token)
	}
	if c.WarehouseID != 77 {
		t.Fatalf("warehouse = %d, want 77 from the file", c.WarehouseID)
	}
	os.Unsetenv("WB_WAREHOUSE_ID")
}

func TestLoadRejectsRateAboveCap(t *testing.T) {
	unsetEnv(t, "BATCH_SIZE")
	t.Setenv("WB_TOKEN", "tok")
	t.Setenv("WB_WAREHOUSE_ID", "42")
	t.Setenv("REQUESTS_PER_SECOND", "6")
	_, err := Load(filepath.Join(t.TempDir(), "none.env"))
	if err == nil || !strings.Contains(err.Error(), "REQUESTS_PER_SECOND") {
		t.Fatalf("err = %v, want REQUESTS_PER_SECOND cap error", err)
	}
}
