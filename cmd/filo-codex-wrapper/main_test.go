package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"

	"github.com/newo-ether/filo/internal/codex"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/service"
)

const testToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func testEndpoint() service.CodexWSEndpoint {
	return service.CodexWSEndpoint{Version: 1, PID: 4242, Port: 4321, Token: testToken,
		Socket: `C:\Users\test\.codex\app-server-control\app-server-control.sock`}
}

func TestPlanInjection(t *testing.T) {
	yes := func(service.CodexWSEndpoint) bool { return true }
	no := func(service.CodexWSEndpoint) bool { return false }
	endpoint := testEndpoint()
	url := "ws://127.0.0.1:4321/"
	prefix := []string{"--remote", url, "--remote-auth-token-env", "FILO_CODEX_REMOTE_TOKEN"}
	env := [2]string{"FILO_CODEX_REMOTE_TOKEN", testToken}
	cases := []struct {
		name      string
		args      []string
		elevated  bool
		endpoint  service.CodexWSEndpoint
		reachable func(service.CodexWSEndpoint) bool
		inject    bool
		argsOut   []string
		envOut    [2]string
	}{
		{"plain elevated invocation injects", nil, true, endpoint, yes, true, prefix, env},
		{"resume injects", []string{"resume"}, true, endpoint, yes, true, append(append([]string{}, prefix...), "resume"), env},
		{"resume with flags injects", []string{"resume", "-m", "gpt"}, true, endpoint, yes, true,
			append(append([]string{}, prefix...), "resume", "-m", "gpt"), env},
		{"not elevated passes through", nil, false, endpoint, yes, false, nil, [2]string{}},
		{"no endpoint passes through", nil, true, service.CodexWSEndpoint{}, yes, false, nil, [2]string{}},
		{"unreachable pump passes through", nil, true, endpoint, no, false, nil, [2]string{}},
		{"exec passes through", []string{"exec", "hello"}, true, endpoint, yes, false, []string{"exec", "hello"}, [2]string{}},
		{"other subcommand passes through", []string{"mcp"}, true, endpoint, yes, false, []string{"mcp"}, [2]string{}},
		{"explicit remote passes through", []string{"--remote", "ws://example:1/", "resume"}, true, endpoint, yes, false,
			[]string{"--remote", "ws://example:1/", "resume"}, [2]string{}},
		{"explicit remote equals form passes through", []string{"--remote=ws://example:1/"}, true, endpoint, yes, false,
			[]string{"--remote=ws://example:1/"}, [2]string{}},
		{"no-daemon passes through", []string{"--no-daemon"}, true, endpoint, yes, false, []string{"--no-daemon"}, [2]string{}},
		{"explicit token env passes through", []string{"--remote-auth-token-env", "X", "resume"}, true, endpoint, yes, false,
			[]string{"--remote-auth-token-env", "X", "resume"}, [2]string{}},
		{"initial prompt", []string{"hello from SSH"}, true, endpoint, yes, true,
			append(append([]string{}, prefix...), "hello from SSH"), env},
		{"flag before command", []string{"-c", "model=gpt", "exec", "hello"}, true, endpoint, yes, false,
			[]string{"-c", "model=gpt", "exec", "hello"}, [2]string{}},
		{"flag with separate value", []string{"--model", "gpt"}, true, endpoint, yes, true,
			append(append([]string{}, prefix...), "--model", "gpt"), env},
		{"version passes through", []string{"--version"}, true, endpoint, yes, false, []string{"--version"}, [2]string{}},
		{"help passes through", []string{"resume", "--help"}, true, endpoint, yes, false, []string{"resume", "--help"}, [2]string{}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			decision := planInjection(testCase.args, testCase.elevated, testCase.endpoint, testCase.reachable)
			if decision.Inject != testCase.inject {
				t.Fatalf("Inject = %v, want %v", decision.Inject, testCase.inject)
			}
			if !reflect.DeepEqual(decision.Args, testCase.argsOut) {
				t.Fatalf("Args = %q, want %q", decision.Args, testCase.argsOut)
			}
			if decision.Env != testCase.envOut {
				t.Fatalf("Env = %q, want %q", decision.Env, testCase.envOut)
			}
		})
	}
}

func TestPlanInjectionNeverRewritesUserArguments(t *testing.T) {
	args := []string{"resume", "--model", strings.Repeat("m", 8)}
	decision := planInjection(args, true, testEndpoint(), func(service.CodexWSEndpoint) bool { return true })
	if !decision.Inject {
		t.Fatal("Expected injection")
	}
	if len(decision.Args) != len(args)+4 {
		t.Fatalf("Args length = %d, want %d", len(decision.Args), len(args)+4)
	}
	for index, arg := range args {
		if decision.Args[index+4] != arg {
			t.Fatalf("Original argument at %d changed: %q", index, decision.Args[index+4])
		}
	}
}

func TestCodexWSEndpointUsable(t *testing.T) {
	if !codexWSEndpointUsable(testEndpoint()) {
		t.Fatal("A complete endpoint must be usable")
	}
	for _, endpoint := range []service.CodexWSEndpoint{
		{}, {Version: 2, Port: 1, Token: testToken}, {Version: 1, Port: 0, Token: testToken},
		{Version: 1, Port: 70000, Token: testToken}, {Version: 1, Port: 1, Token: ""},
	} {
		if codexWSEndpointUsable(endpoint) {
			t.Fatalf("Endpoint %+v must not be usable", endpoint)
		}
	}
}

func TestElevatedLaunchUsesOnlyReadyDaemon(t *testing.T) {
	for _, ready := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+testToken || r.URL.Path != "/" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if !ready {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			conn, err := codex.UpgradeWebSocket(w, r)
			if err != nil {
				t.Error(err)
				return
			}
			conn.Terminate()
		}))
		endpoint := testEndpoint()
		endpoint.Port = server.Listener.Addr().(*net.TCPAddr).Port
		args := []string{"resume", "private-test"}
		decision := planInjection(args, true, endpoint, probeDaemon)
		if decision.Inject != ready {
			t.Fatalf("ready=%v inject=%v", ready, decision.Inject)
		}
		if !ready && (decision.Env != [2]string{} || !reflect.DeepEqual(args, decision.Args)) {
			t.Fatal("unavailable daemon changed the launch")
		}
		endpoint.Token = "expired"
		if planInjection(args, true, endpoint, probeDaemon).Inject {
			t.Fatal("expired endpoint admitted")
		}
		server.Close()
	}
}
