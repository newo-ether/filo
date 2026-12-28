package codexshim

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// All processes below are copies of this test executable. The fixture keeps
// stdin open in the test process even after the mock tray owner has exited.
const fixtureRole = "FILO_TEST_DESKTOP_ROLE"

func init() {
	fixtureBackend = func() {
		if os.Getenv(fixtureRole) != "shim" {
			return
		}
		root := os.Getenv("LOCALAPPDATA")
		self, err := os.Executable()
		if err != nil {
			panic(err)
		}
		cmd := fixtureCmd(self, "tool")
		cmd.Env = append(cmd.Env, helperEnv+"=")
		if err := cmd.Start(); err != nil {
			panic(err)
		}
		for name, pid := range map[string]int{"tool": cmd.Process.Pid, "backend": os.Getpid()} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(strconv.Itoa(pid)), 0600); err != nil {
				panic(err)
			}
		}
		_ = cmd.Process.Release()
		if os.Getenv("FILO_TEST_MODE") == "exec" {
			time.Sleep(30 * time.Second)
			os.Exit(1)
		}
	}
}

func fixtureCmd(path, role string) *exec.Cmd {
	cmd := exec.Command(path, "-test.run=^TestDesktopFixture$")
	cmd.Env = append(os.Environ(), fixtureRole+"="+role)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}

func TestDesktopFixture(t *testing.T) {
	role := os.Getenv(fixtureRole)
	if role == "" {
		return
	}
	root := os.Getenv("LOCALAPPDATA")
	self := testHelperBinary(t)
	launch := func(path, name string) {
		cmd := fixtureCmd(path, name)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(strconv.Itoa(cmd.Process.Pid)), 0600); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Process.Release()
	}
	switch role {
	case "tray":
		launch(self, "utility")
	case "utility":
		launch(os.Getenv("FILO_TEST_SHIM_PATH"), "shim")
	case "shim":
		args := []string{"app-server", "--stdio"}
		if os.Getenv("FILO_TEST_MODE") == "exec" {
			args = []string{"exec-server", "--remote", "test"}
		}
		env := append(os.Environ(), helperEnv+"=ws-echo", helperArgsFileEnv+"="+filepath.Join(root, "args"))
		os.Exit(Run(Options{Args: args, Environ: env, ResolveReal: func() (string, error) { return self, nil }}))
	case "tool":
	default:
		t.Fatalf("bad fixture role %q", role)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(filepath.Join(root, "exit-"+role)); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func fixtureUntil(t *testing.T, label string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		if ready() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", label)
}

// Pin each test process so neither assertions nor cleanup target a reused PID.
func fixtureHandle(t *testing.T, root, name string) windows.Handle {
	t.Helper()
	var h windows.Handle
	fixtureUntil(t, name, func() bool {
		b, err := os.ReadFile(filepath.Join(root, name))
		pid, conv := strconv.Atoi(string(b))
		if err != nil || conv != nil || pid < 1 {
			return false
		}
		h, err = windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
		return err == nil
	})
	t.Cleanup(func() {
		if !fixtureExited(h) {
			_ = windows.TerminateProcess(h, 0)
			_, _ = windows.WaitForSingleObject(h, 3000)
		}
		windows.CloseHandle(h)
	})
	return h
}

func fixtureExited(h windows.Handle) bool {
	s, err := windows.WaitForSingleObject(h, 0)
	return err == nil && s == windows.WAIT_OBJECT_0
}

type fixtureTree struct {
	root                         string
	tray, utility, shim, backend windows.Handle
	input                        *os.File
}

func launchFixture(t *testing.T, mode string) fixtureTree {
	t.Helper()
	return launchInDirectory(t, mode, filepath.Join(t.TempDir(), "test desktop"))
}

func launchInDirectory(t *testing.T, mode, root string) fixtureTree {
	t.Helper()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	self := testHelperBinary(t)
	tray := filepath.Join(root, "ChatGPT.exe")
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tray); os.IsNotExist(err) {
		if err := os.WriteFile(tray, b, 0700); err != nil {
			t.Fatal(err)
		}
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close(); w.Close() })
	cmd := fixtureCmd(tray, "tray")
	cmd.Env = append(cmd.Env, "LOCALAPPDATA="+root, "FILO_TEST_MODE="+mode, "FILO_TEST_SHIM_PATH="+self)
	cmd.Stdin, cmd.Stdout = r, nil
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if err = os.WriteFile(filepath.Join(root, "tray"), []byte(strconv.Itoa(cmd.Process.Pid)), 0600); err != nil {
		t.Fatal(err)
	}
	f := fixtureTree{root: root, input: w}
	f.tray = fixtureHandle(t, root, "tray")
	f.utility = fixtureHandle(t, root, "utility")
	f.shim = fixtureHandle(t, root, "shim")
	f.backend = fixtureHandle(t, root, "backend")
	if mode != "exec" {
		fixtureUntil(t, "published endpoint", func() bool {
			_, err := Discover(filepath.Join(root, "Filo", RuntimeFileName))
			return err == nil
		})
	}
	return f
}

func TestDesktopLifetime(t *testing.T) {
	for _, mode := range []string{"tray", "exec", "hard-kill", "stdin", "broken-output"} {
		t.Run(mode, func(t *testing.T) {
			f := launchFixture(t, mode)
			tool := fixtureHandle(t, f.root, "tool")
			switch mode {
			case "tray", "exec":
				if err := os.WriteFile(filepath.Join(f.root, "exit-tray"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				fixtureUntil(t, "tray exit", func() bool { return fixtureExited(f.tray) })
			case "hard-kill":
				if err := windows.TerminateProcess(f.shim, 1); err != nil {
					t.Fatal(err)
				}
			case "stdin":
				f.input.Close()
			case "broken-output":
				if _, err := fmt.Fprintln(f.input, `{"method":"close-test-socket"}`); err != nil {
					t.Fatal(err)
				}
			}
			fixtureUntil(t, "shim and backend exit", func() bool { return fixtureExited(f.shim) && fixtureExited(f.backend) })
			if fixtureExited(f.utility) || fixtureExited(tool) {
				t.Fatal("unrelated utility or independently launched tool was killed")
			}
			if mode != "hard-kill" {
				for _, name := range []string{RuntimeFileName, TokenFileName} {
					if _, err := os.Stat(filepath.Join(f.root, "Filo", name)); !os.IsNotExist(err) {
						t.Fatalf("stale file %s: %v", name, err)
					}
				}
			}
		})
	}
}

func TestDesktopRestartAfterKill(t *testing.T) {
	root := filepath.Join(t.TempDir(), "same desktop")
	for i := 0; i < 3; i++ {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			// Only clear fixture PID markers. Preserve the stale publication,
			// credential and directory exactly as an abrupt exit left them.
			for _, marker := range []string{"tray", "utility", "shim", "backend", "tool"} {
				_ = os.Remove(filepath.Join(root, marker))
			}
			f := launchInDirectory(t, "restart", root)
			fixtureHandle(t, root, "tool")
			fixtureUntil(t, "replacement publication", func() bool {
				record, err := Discover(filepath.Join(root, "Filo", RuntimeFileName))
				pid, _ := os.ReadFile(filepath.Join(root, "shim"))
				return err == nil && strconv.Itoa(record.PID) == string(pid)
			})
			if err := windows.TerminateProcess(f.shim, 1); err != nil {
				t.Fatal(err)
			}
			fixtureUntil(t, "old server exit", func() bool { return fixtureExited(f.shim) && fixtureExited(f.backend) })
		})
	}
}

func TestDesktopIndependentJobs(t *testing.T) {
	a, b := launchFixture(t, "first"), launchFixture(t, "second")
	fixtureHandle(t, a.root, "tool")
	fixtureHandle(t, b.root, "tool")
	if err := windows.TerminateProcess(a.shim, 1); err != nil {
		t.Fatal(err)
	}
	fixtureUntil(t, "first backend", func() bool { return fixtureExited(a.backend) })
	if fixtureExited(b.backend) || fixtureExited(b.shim) {
		t.Fatal("another desktop lost its backend")
	}
	b.input.Close()
	fixtureUntil(t, "second backend", func() bool { return fixtureExited(b.backend) && fixtureExited(b.shim) })
}
