package main

import (
	"bytes"
	"strings"
	"testing"
)

func runCapture(args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestRunVersion(t *testing.T) {
	code, stdout, _ := runCapture("version")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if stdout != "dev\n" {
		t.Fatalf("stdout = %q, want %q", stdout, "dev\n")
	}
}

func TestRunUnknownCommand(t *testing.T) {
	if code, _, _ := runCapture("nope"); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestRunWithoutCommandShowsUsage(t *testing.T) {
	code, _, stderr := runCapture()
	if code != 2 || !strings.Contains(stderr, "solidtime-mcp stdio") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestHelp(t *testing.T) {
	code, stdout, _ := runCapture("help")
	if code != 0 || !strings.Contains(stdout, "SOLIDTIME_API_TOKEN") {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
}

func clearEnv(t *testing.T) {
	for _, k := range []string{"SOLIDTIME_API_TOKEN", "SOLIDTIME_API_URL", "SOLIDTIME_ORGANIZATION_ID", "SOLIDTIME_MCP_READ_ONLY", "SOLIDTIME_MCP_TOKEN"} {
		t.Setenv(k, "")
	}
}

func TestStdioNeedsAPIToken(t *testing.T) {
	clearEnv(t)
	code, _, stderr := runCapture("stdio")
	if code != 1 || !strings.Contains(stderr, "SOLIDTIME_API_TOKEN") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestInvalidReadOnlyEnv(t *testing.T) {
	clearEnv(t)
	t.Setenv("SOLIDTIME_API_TOKEN", "tok")
	t.Setenv("SOLIDTIME_MCP_READ_ONLY", "maybe")
	code, _, stderr := runCapture("stdio")
	if code != 1 || !strings.Contains(stderr, "SOLIDTIME_MCP_READ_ONLY") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestServeRefusesRemoteAddressByDefault(t *testing.T) {
	clearEnv(t)
	t.Setenv("SOLIDTIME_API_TOKEN", "tok")
	t.Setenv("SOLIDTIME_MCP_TOKEN", "0123456789abcdef")
	code, _, stderr := runCapture("serve", "--addr", "0.0.0.0:8767")
	if code != 1 || !strings.Contains(stderr, "--allow-remote") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestServeNeedsALongEnoughBearerToken(t *testing.T) {
	clearEnv(t)
	t.Setenv("SOLIDTIME_API_TOKEN", "tok")
	for _, token := range []string{"", "short"} {
		t.Setenv("SOLIDTIME_MCP_TOKEN", token)
		code, _, stderr := runCapture("serve")
		if code != 1 || !strings.Contains(stderr, "SOLIDTIME_MCP_TOKEN") {
			t.Fatalf("token %q: exit %d, stderr %q", token, code, stderr)
		}
	}
}

func TestUnexpectedArgument(t *testing.T) {
	clearEnv(t)
	t.Setenv("SOLIDTIME_API_TOKEN", "tok")
	if code, _, _ := runCapture("stdio", "extra"); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}
