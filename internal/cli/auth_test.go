package cli

import (
	"strings"
	"testing"
)

func TestAuthStatusWithoutToken(t *testing.T) {
	h := newHarness(t)
	out, errOut, code := h.run("auth", "status")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, w := range []string{"Token source: none", "not logged in", "60/60 requests remaining", "resets at", "60 requests/hour", `gh auth login`, "GITHUB_TOKEN"} {
		if !strings.Contains(out, w) {
			t.Errorf("stdout missing %q:\n%s", w, out)
		}
	}
	if errOut != "" {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestAuthStatusWithToken(t *testing.T) {
	for name, tc := range map[string]struct {
		args   []string
		env    map[string]string
		source string
	}{
		"flag":         {[]string{"--token", "good"}, nil, "--token flag"},
		"GITHUB_TOKEN": {nil, map[string]string{"GITHUB_TOKEN": "good"}, "GITHUB_TOKEN"},
		"GH_TOKEN":     {nil, map[string]string{"GH_TOKEN": "good"}, "GH_TOKEN"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.srv.RequireToken("good")
			for k, v := range tc.env {
				h.env[k] = v
			}
			out, errOut, code := h.run(append([]string{"auth", "status"}, tc.args...)...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			for _, w := range []string{"Token source: " + tc.source, "User:         tester", "4999/5000 requests remaining"} {
				if !strings.Contains(out, w) {
					t.Errorf("stdout missing %q:\n%s", w, out)
				}
			}
			if strings.Contains(out, "Unauthenticated") || strings.Contains(out, "good") && strings.Contains(out, "Bearer") {
				t.Errorf("stdout = %q", out)
			}
		})
	}
}

func TestAuthStatusRejectedToken(t *testing.T) {
	h := newHarness(t)
	h.srv.RequireToken("good")
	out, errOut, code := h.run("auth", "status", "--token", "bad")
	if code == 0 {
		t.Fatal("expected a non-zero exit")
	}
	if !strings.Contains(errOut, "rejected the token from --token flag") || !strings.Contains(errOut, "gh auth login") {
		t.Errorf("stderr = %q", errOut)
	}
	if strings.Contains(errOut+out, "bad\n") && strings.Contains(errOut+out, "Bearer") {
		t.Error("the token must not be printed")
	}
	if !strings.Contains(out, "Token source: --token flag") {
		t.Errorf("stdout = %q", out)
	}
}

func TestAuthStatusShowsExhaustedLimit(t *testing.T) {
	h := newHarness(t)
	h.srv.RateLimited(true)
	out, _, code := h.run("auth", "status")
	if code != 0 || !strings.Contains(out, "0/60 requests remaining") {
		t.Errorf("exit %d, stdout %q", code, out)
	}
}

func TestAuthStatusRejectsArgs(t *testing.T) {
	if _, errOut, code := newHarness(t).run("auth", "status", "extra"); code == 0 || !strings.Contains(errOut, "unknown command") && !strings.Contains(errOut, "accepts 0 arg") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	if out, _, code := newHarness(t).run("auth"); code != 0 || !strings.Contains(out, "status") {
		t.Errorf("bare auth should show help: exit %d, %q", code, out)
	}
}
