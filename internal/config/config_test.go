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
	t.Setenv("WB_WAREHOUSES", "Основной=42")
	t.Setenv("BATCH_SIZE", "1001")
	_, err := Load(filepath.Join(t.TempDir(), "none.env"))
	if err == nil || !strings.Contains(err.Error(), "BATCH_SIZE") {
		t.Fatalf("err = %v, want BATCH_SIZE limit error", err)
	}
}

func TestLoadDefaults(t *testing.T) {
	unsetEnv(t, "BATCH_SIZE", "REQUESTS_PER_SECOND", "WORKERS")
	t.Setenv("WB_TOKEN", "tok")
	t.Setenv("WB_WAREHOUSES", "Основной=42")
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
	unsetEnv(t, "WB_WAREHOUSES", "BATCH_SIZE", "REQUESTS_PER_SECOND")
	t.Setenv("WB_TOKEN", "from-env")
	envFile := filepath.Join(t.TempDir(), ".env")
	body := "WB_TOKEN=from-file\nWB_WAREHOUSES=Основной=77,Люберцы=78\n# comment\n"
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
	if c.Warehouses["Основной"] != 77 || c.Warehouses["Люберцы"] != 78 {
		t.Fatalf("warehouses = %v, want Основной=77 and Люберцы=78 from the file", c.Warehouses)
	}
	os.Unsetenv("WB_WAREHOUSES")
}

func TestLoadRejectsRateAboveCap(t *testing.T) {
	unsetEnv(t, "BATCH_SIZE")
	t.Setenv("WB_TOKEN", "tok")
	t.Setenv("WB_WAREHOUSES", "Основной=42")
	t.Setenv("REQUESTS_PER_SECOND", "6")
	_, err := Load(filepath.Join(t.TempDir(), "none.env"))
	if err == nil || !strings.Contains(err.Error(), "REQUESTS_PER_SECOND") {
		t.Fatalf("err = %v, want REQUESTS_PER_SECOND cap error", err)
	}
}

func TestParseWarehouses(t *testing.T) {
	ok, err := parseWarehouses("Основной=865270, Люберцы=644556")
	if err != nil || ok["Основной"] != 865270 || ok["Люберцы"] != 644556 {
		t.Fatalf("got %v, %v", ok, err)
	}
	for _, bad := range []string{"", "Основной", "=5", "Основной=abc", "Основной=0", "A=1,A=2"} {
		if _, err := parseWarehouses(bad); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}
