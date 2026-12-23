//go:build !windows

package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseEnv(t *testing.T) {
	got := parseEnv([]byte("welcome!\nX=0\n__VMUP_ENV__\nPATH=/a:/b\nCLOUDSDK_PYTHON=/usr/bin/python3\nA=b=c\n"))
	want := map[string]string{"PATH": "/a:/b", "CLOUDSDK_PYTHON": "/usr/bin/python3", "A": "b=c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// As when started from the Dock: a bare environment, and a shell whose startup
// files know where gcloud is.
func TestImportShellEnv(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "shell")
	script := "#!/bin/sh\necho hello\nexport PATH=/sdk/bin:/usr/bin CLOUDSDK_CONFIG=/cfg OTHER=x\nshift 3\neval \"$1\"\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	t.Setenv("TERM", "")
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("CLOUDSDK_CONFIG", "")
	t.Setenv("OTHER", "")
	importShellEnv(context.Background())
	if p := os.Getenv("PATH"); !strings.HasPrefix(p, "/sdk/bin:/usr/bin:/bin") {
		t.Errorf("PATH = %s", p)
	}
	if os.Getenv("CLOUDSDK_CONFIG") != "/cfg" || os.Getenv("OTHER") != "" {
		t.Errorf("CLOUDSDK_CONFIG = %q, OTHER = %q", os.Getenv("CLOUDSDK_CONFIG"), os.Getenv("OTHER"))
	}
}
