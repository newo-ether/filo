package linuxinstall

// A single executable carries the private helpers, setup UI and all native
// plugin content. No client-specific installer needs elevated privileges.
import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/service"
	"github.com/newo-ether/filo/internal/tunnel"
	"golang.org/x/sys/unix"
)

// Set only by the clean release builder. Upgrade order must not depend on timestamps.
var releaseAncestors string

type options struct {
	Transport                                        string
	Action, Clients, Bind, Expected, ExpectedClients string
	Port                                             int
	Keep, JSON                                       bool
}

type status struct {
	State    string   `json:"state"`
	Revision string   `json:"revision"`
	Modified bool     `json:"modified"`
	Clients  []string `json:"clients"`
	Detected []string `json:"detected"`
	Port     int      `json:"port"`
	Bind     string   `json:"bind"`
}

func (p layout) status(m manager, r receipt) status {
	result := status{"NotInstalled", r.Revision, r.Modified, r.Clients, p.detected(), r.Port, r.Bind}
	if result.Clients == nil {
		result.Clients = []string{}
	}
	if _, err := os.Lstat(p.journal()); !os.IsNotExist(err) {
		result.State = "Busy"
		return result
	}
	if r.Installed {
		result.State = "Stopped"
		if p.verifyManaged(r) != nil || p.verifyUnits(m, true) != nil {
			result.State = "Unrecognized"
		} else if running(m) {
			result.State = "Running"
		}
	}
	return result
}

func dispatch(opts options, m manager, u ui, out io.Writer) error {
	if opts.Action == "identity" {
		revision, modified := service.BuildIdentity()
		return json.NewEncoder(out).Encode(map[string]any{"product": "Filo", "revision": revision, "modified": modified, "schema": 1, "ancestors": strings.Fields(releaseAncestors), "management": 1})
	}
	p, err := paths()
	if err != nil {
		return err
	}
	if opts.Action == "status" || opts.Action == "list-clients" {
		r, _, err := p.previous()
		if err != nil {
			return err
		}
		s := p.status(m, r)
		if opts.JSON {
			return json.NewEncoder(out).Encode(s)
		}
		u.banner()
		fmt.Fprintf(out, "  %s    %s\n", s.State, s.Revision)
		for _, c := range clients {
			if slices.Contains(s.Detected, c.id) || slices.Contains(s.Clients, c.id) {
				fmt.Fprintf(out, "  %-22s  %s\n", c.id, c.label)
			}
		}
		return nil
	}
	lock, err := p.lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = p.recover(m); err != nil {
		return err
	}
	r, snap, err := p.previous()
	if err != nil {
		return err
	}
	if opts.Expected == "absent" && r.Installed || opts.Expected != "" && opts.Expected != "absent" && opts.Expected != r.Revision {
		return errors.New("installed version changed, refresh the service page")
	}
	if opts.ExpectedClients != "" && opts.ExpectedClients != strings.Join(r.Clients, ",") &&
		!(opts.ExpectedClients == "none" && len(r.Clients) == 0) {
		return errors.New("selected clients changed, refresh the service page")
	}
	if opts.Action == "install" || opts.Action == "upgrade" || opts.Action == "uninstall" {
		if opts.Action == "uninstall" && snap.data == nil {
			if opts.JSON {
				return json.NewEncoder(out).Encode(p.status(m, r))
			}
			return nil
		}
		u.banner()
		chosen := r.Clients
		if opts.Action == "install" {
			if opts.Clients != "" {
				chosen, err = canonical(strings.Split(opts.Clients, ","))
			} else if opts.JSON {
				return errors.New("missing client selection")
			} else {
				chosen, err = p.selectClients(r.Clients, u)
				if err == nil && opts.Transport == "" && !r.Installed && r.Transport == "" {
					opts.Transport, err = selectTransport(u)
				}
			}
			if err != nil {
				return err
			}
		}
		if len(chosen) == 0 {
			return errors.New("Filo is not installed")
		}
		u.step(1, tr("account"))
		next, err := p.next(r, chosen, opts)
		if err != nil {
			return err
		}
		if next.Installed && (!r.Installed || r.Port != next.Port) {
			endpoint := net.JoinHostPort(next.Bind, strconv.Itoa(next.Port))
			listener, e := net.Listen("tcp4", endpoint)
			if e != nil {
				return fmt.Errorf("gateway port %d unavailable or in use", next.Port)
			}
			listener.Close()
		}
		plan, err := p.plan(r, snap, &next, opts)
		if err != nil {
			return err
		}
		if err = p.commit(m, r, next, plan, &u); err != nil {
			return err
		}
		if next.Installed {
			u.ok(fmt.Sprintf("%s %d", tr("ready"), next.Port))
			u.ok(tr("pair") + ": '" + strings.ReplaceAll(p.binary, "'", "'\\''") + "' pair")
		} else {
			u.ok(tr("removedTitle"))
		}
		r = next
	} else {
		if err = p.verifyManaged(r); err != nil {
			return err
		}
		if err = p.verifyUnits(m, true); err != nil {
			return err
		}
		switch opts.Action {
		case "pair":
			if _, e := unix.IoctlGetTermios(int(os.Stdout.Fd()), unix.TCGETS); !opts.JSON && e != nil {
				return errors.New("pairing requires an interactive terminal")
			}
			return p.pair(r, out)
		case "start", "restart", "stop":
			if opts.Action != "start" {
				if err = stop(m); err != nil {
					return err
				}
			}
			if opts.Action != "stop" {
				if err = p.start(m, r); err != nil {
					return err
				}
			}
			u.ok("Filo " + p.status(m, r).State)
		default:
			return errors.New("unsupported management command")
		}
	}
	if opts.JSON {
		return json.NewEncoder(out).Encode(p.status(m, r))
	}
	return nil
}
func (p layout) pair(r receipt, w io.Writer) error {
	data, err := readFile(filepath.Join(p.gateway, "token"), 128)
	if err != nil || digest(data.data) != r.Files["token"] {
		return errors.New("pairing credential unavailable")
	}
	address := ""
	if r.Transport == "both" || r.Transport == "tailcat" {
		address, _ = tunnel.Address(p.gateway)
	}
	return json.NewEncoder(w).Encode(map[string]any{"transport": r.Transport, "tailcat": address, "bind": r.Bind, "port": r.Port, "token": strings.TrimSpace(string(data.data))})
}

func Handle(args []string) (int, bool) {
	if len(args) == 0 || !slices.Contains([]string{"install", "upgrade", "uninstall", "start", "restart", "stop", "status", "pair", "list-clients", "identity"}, args[0]) {
		return 0, false
	}
	opts := options{Action: args[0]}
	f := flag.NewFlagSet(opts.Action, flag.ContinueOnError)
	f.BoolVar(&opts.JSON, "json", false, "output one management reply")
	f.StringVar(&opts.Expected, "expected", "", "expected installed revision")
	f.StringVar(&opts.ExpectedClients, "expected-clients", "", "expected saved client IDs or none")
	if opts.Action == "install" {
		f.StringVar(&opts.Clients, "clients", "", "comma-separated client IDs")
		f.StringVar(&opts.Transport, "transport", "", "ip, tailcat or both")
		f.StringVar(&opts.Bind, "bind", "", "gateway address")
		f.IntVar(&opts.Port, "port", 0, "gateway port")
	}
	if opts.Action == "uninstall" {
		f.BoolVar(&opts.Keep, "keep-settings", false, "keep pairing credentials and configuration")
	}
	if err := f.Parse(args[1:]); err != nil || f.NArg() != 0 {
		return 2, true
	}
	_, err := unix.IoctlGetTermios(int(os.Stdout.Fd()), unix.TCGETS)
	u := ui{os.Stdout, err == nil && !opts.JSON && os.Getenv("TERM") != "dumb" && os.Getenv("NO_COLOR") == ""}
	if opts.JSON {
		u.out = io.Discard
	}
	if err = dispatch(opts, systemd{}, u, os.Stdout); err != nil {
		if errors.Is(err, cancelled) {
			return 130, true
		}
		if !opts.JSON && installerLanguage() != 0 && (opts.Action == "install" || opts.Action == "upgrade" || opts.Action == "uninstall") {
			fmt.Fprintln(os.Stderr, "Filo:", tr("error"), err)
		} else {
			fmt.Fprintln(os.Stderr, "Filo:", err)
		}
		return 1, true
	}
	return 0, true
}
