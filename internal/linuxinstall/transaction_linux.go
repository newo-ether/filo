package linuxinstall

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/newo-ether/filo/internal/localuser"
	"golang.org/x/sys/unix"
)

// A private write-ahead record survives loss of the terminal, interrupted
// downloads and a killed installer. Roll back only exact images we wrote.
type undo struct {
	Path    string
	Data    []byte
	Mode    os.FileMode
	Applied string
	NewMode os.FileMode
	Patch   bool
}
type recovery struct {
	Owner   string
	Before  receipt
	Running bool
	Steps   []undo
}

func (p layout) journal() string { return filepath.Join(p.state, "rollback.json") }

func afterDigest(s snapshot) string {
	if s.data == nil {
		return ""
	}
	return digest(s.data)
}

func (c changes) record(old receipt, active bool) error {
	j := recovery{Owner: localuser.UID(), Before: old, Running: active}
	for _, ch := range c.files {
		j.Steps = append(j.Steps, undo{ch.path, ch.before.data, ch.before.mode, afterDigest(ch.after), ch.after.mode, ch.patch})
	}
	data := encoded(j)
	if len(data) > maxPayload {
		return errors.New("installation backup exceeds its size limit")
	}
	return writeAtomic(c.paths.journal(), snapshot{data, 0600})
}
func (p layout) recover(m manager) error {
	backup, err := readFile(p.journal(), maxPayload)
	if err != nil || backup.data == nil {
		return err
	}
	var r recovery
	if json.Unmarshal(backup.data, &r) != nil || r.Owner != localuser.UID() || len(r.Steps) > 128 {
		return errors.New("invalid recovery record")
	}
	if err = p.verifyUnits(m, true); err != nil {
		return err
	}
	if err = stop(m); err != nil {
		return err
	}
	if !r.Before.Installed {
		if _, e := os.Lstat(filepath.Join(p.units, serviceUnit)); e == nil {
			if _, e = m.run("disable", serviceUnit); e != nil {
				return e
			}
		}
	}
	slices.Reverse(r.Steps)
	for _, item := range r.Steps {
		if item.Mode&^0777 != 0 || item.Mode&0022 != 0 || p.check(item.Path, false) != nil {
			return errors.New("invalid recovery target")
		}
		ch := change{path: item.Path, patch: item.Patch}
		now, err := ch.current()
		if err != nil {
			return err
		}
		before := snapshot{item.Data, item.Mode}
		if equal(now, before) {
			continue
		}
		if afterDigest(now) != item.Applied || now.mode != item.NewMode {
			return fmt.Errorf("external changes preserved in %s during rollback", filepath.Base(item.Path))
		}
		if err = writeAtomic(item.Path, before); err != nil {
			return err
		}
	}
	if _, err = m.run("daemon-reload"); err != nil {
		return err
	}
	if r.Before.Installed {
		if _, err = m.run("enable", filepath.Join(p.units, serviceUnit)); err != nil {
			return err
		}
		if r.Running {
			if err = p.start(m, r.Before); err != nil {
				return err
			}
		}
	}
	return writeAtomic(p.journal(), snapshot{})
}

func (p layout) commit(m manager, old, after receipt, plan changes, render *ui) (err error) {
	if err = p.verifyUnits(m, old.Installed); err != nil {
		return err
	}
	active := old.Installed && running(m)
	if err = plan.record(old, active); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			original := err
			if restore := p.recover(m); restore != nil {
				err = fmt.Errorf("%w; rollback pending: %w", original, restore)
			} else {
				err = fmt.Errorf("%w (previous installation restored)", original)
			}
		}
	}()
	if old.Installed {
		if err = stop(m); err != nil {
			return err
		}
		if !after.Installed {
			if _, err = m.run("disable", serviceUnit); err != nil {
				return err
			}
		}
	}
	render.step(2, "Updating selected integrations")
	for _, ch := range plan.files {
		if err = plan.apply(ch); err != nil {
			return err
		}
	}
	render.step(3, "Applying user services")
	if _, err = m.run("daemon-reload"); err != nil {
		return err
	}
	if after.Installed {
		if _, err = m.run("enable", filepath.Join(p.units, serviceUnit)); err != nil {
			return err
		}
		if err = p.verifyUnits(m, true); err != nil {
			return err
		}
	}
	render.step(4, "Checking installed components")
	for _, ch := range plan.files {
		now, e := ch.current()
		if e != nil || !equal(ch.after, now) {
			return fmt.Errorf("failed to verify %s", filepath.Base(ch.path))
		}
	}
	if after.Installed {
		if err = p.start(m, after); err != nil {
			return err
		}
	} else if err = p.verifyUnits(m, false); err != nil {
		return err
	}
	if err = writeAtomic(p.journal(), snapshot{}); err != nil {
		return err
	}
	cleanPluginDirs(old, after)
	return nil
}

// Only remove our own empty directories. Other files, plugin settings and
// every native profile are retained. Removing a nonempty directory fails.
func cleanPluginDirs(old, next receipt) {
	if old.Claude != "" && next.Claude == "" {
		root := filepath.Join(old.Claude, "skills", "filo-observer")
		for _, dir := range []string{"hooks", ".claude-plugin", "."} {
			_ = unix.Rmdir(filepath.Join(root, dir))
		}
	}
	if old.Code != "" && next.Code == "" {
		_ = unix.Rmdir(filepath.Join(old.Code, "plugins", "filo-terminal"))
	}
}

func (p layout) verifyManaged(r receipt) error {
	if !r.Installed {
		return errors.New("Filo not installed")
	}
	for key, path := range map[string]string{"binary": p.binary, "worker": filepath.Join(p.units, workerUnit), "service": filepath.Join(p.units, serviceUnit), "token": filepath.Join(p.gateway, "token"), "public-config": filepath.Join(p.gateway, "config.json"), "worker-key": filepath.Join(p.root, "token"), "worker-config": filepath.Join(p.root, "config.json")} {
		if err := p.check(path, false); err != nil {
			return err
		}
		entry, err := readFile(path, maxPayload)
		if err != nil || entry.data == nil || !bytes.Equal([]byte(r.Files[key]), []byte(digest(entry.data))) {
			return errors.New("unrecognized Filo installation")
		}
	}
	return nil
}
