package app

import "testing"

func mapEnv(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestPlatformDefaultPaths(t *testing.T) {
	windows := mapEnv(map[string]string{"USERPROFILE": `C:\Users\Researcher`, "APPDATA": `C:\Users\Researcher\AppData\Roaming`})
	if got := DefaultVaultDir("windows", windows); got != `C:\Users\Researcher\Synthesis` {
		t.Fatalf("Windows vault path = %q", got)
	}
	if got := DefaultAppDataDir("windows", windows); got != `C:\Users\Researcher\AppData\Roaming\Synthesis` {
		t.Fatalf("Windows app data path = %q", got)
	}
	linux := mapEnv(map[string]string{"HOME": "/home/researcher"})
	if got := DefaultVaultDir("linux", linux); got != "/home/researcher/Synthesis" {
		t.Fatalf("Linux vault path = %q", got)
	}
}

func TestRuntimeConfigRejectsUnsafeHostedSettings(t *testing.T) {
	getEnv := mapEnv(map[string]string{"SYNTHESIS_HOST": "0.0.0.0"})
	if _, err := LoadConfig(getEnv); err == nil {
		t.Fatal("non-loopback host accepted without trusted proxy boundary")
	}
	for _, input := range []string{"http://example.com/v1", "https://example.com/v1?secret=1"} {
		getEnv = mapEnv(map[string]string{"SYNTHESIS_API_BASE": input})
		if _, err := LoadConfig(getEnv); err == nil {
			t.Fatalf("unsafe provider %q accepted", input)
		}
	}
}
