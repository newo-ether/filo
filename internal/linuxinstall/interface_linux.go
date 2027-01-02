package linuxinstall

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type ui struct {
	out  io.Writer
	ansi bool
}

func (u ui) paint(code, body string) string {
	if !u.ansi {
		return body
	}
	return "\x1b[" + code + "m" + body + "\x1b[0m"
}
func (u ui) banner() {
	if u.ansi {
		fmt.Fprintf(u.out, "\n  %s\n  %s  %s %s\n  %s\n\n", u.paint("96;1", "╭── ◆ Filo "+strings.Repeat("─", 37)), u.paint("90", "│"), tr("bridge"), u.paint("90", "· Linux"), u.paint("90", "╰"+strings.Repeat("─", 47)))
	} else {
		fmt.Fprint(u.out, "\n  +-- * Filo ------------------------------------\n  |  "+tr("bridge")+" - Linux\n  +-----------------------------------------------\n\n")
	}
}

func (u ui) step(n int, text string) {
	full, empty := "=", "-"
	if u.ansi {
		full, empty = "━", "─"
	}
	fmt.Fprintf(u.out, "  %s%s %s %s\n", u.paint("96", strings.Repeat(full, n*2)), u.paint("90", strings.Repeat(empty, 8-n*2)), u.paint("90", fmt.Sprintf("[%d/4]", n)), u.paint("97;1", text))
}
func (u ui) ok(message string) {
	mark := "OK"
	if u.ansi {
		mark = u.paint("90", "│") + "  " + u.paint("92", "✓")
	}
	fmt.Fprintln(u.out, "  "+mark+" "+message)
}

var cancelled = errors.New("installation cancelled")

func (p layout) selectClients(old []string, u ui) ([]string, error) {
	tty, e := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if e != nil {
		return nil, errors.New("interactive selection requires a terminal or --clients")
	}
	defer tty.Close()
	fd := int(tty.Fd())
	reader := bufio.NewReader(tty)
	detected := p.detected()
	active := map[string]bool{}
	for _, id := range old {
		active[id] = true
	}
	selected := func() []string {
		ids := []string{}
		for _, v := range clients {
			if active[v.id] {
				ids = append(ids, v.id)
			}
		}
		return ids
	}
	label := func(c client) string {
		if slices.Contains(detected, c.id) {
			return c.label
		}
		return c.label + u.paint("90", "  ("+tr("missing")+")")
	}
	size, _ := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	mode, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	heading := tr("select") + " (Linux)"
	keys := "↑/↓ " + tr("keys")
	width := max(49, displayCells(heading)+5, displayCells(keys)+3)
	for _, client := range clients {
		width = max(width, displayCells(client.label)+displayCells(tr("missing"))+11)
	}
	if !u.ansi || err != nil || size == nil || int(size.Col) < width || int(size.Row) < max(16, len(clients)+3) {
		fmt.Fprintln(tty, "  "+heading)
		for i, c := range clients {
			fmt.Fprintf(tty, "  %2d  %s\n", i+1, label(c))
		}
		fmt.Fprint(tty, "  "+tr("numbers")+" > ")
		line, err := reader.ReadString('\n')
		if err != nil || strings.TrimSpace(line) == "" {
			return nil, cancelled
		}
		ids := []string{}
		for i, c := range clients {
			if strings.TrimSpace(line) == "a" || slices.Contains(strings.Fields(strings.ReplaceAll(line, ",", " ")), fmt.Sprint(i+1)) {
				ids = append(ids, c.id)
			}
		}
		return canonical(ids)
	}
	input := *mode
	input.Lflag &^= unix.ICANON | unix.ECHO | unix.ISIG
	input.Cc[unix.VMIN] = 1
	input.Cc[unix.VTIME] = 0
	aborted := make(chan os.Signal, 1)
	signal.Notify(aborted, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(aborted)
	if err = unix.IoctlSetTermios(fd, unix.TCSETS, &input); err != nil {
		return nil, err
	}
	defer unix.IoctlSetTermios(fd, unix.TCSETS, mode)
	fmt.Fprint(tty, "\x1b[?25l")
	defer fmt.Fprint(tty, "\x1b[?25h")
	pos := 0
	for {
		fmt.Fprintf(tty, "  %s %s\x1b[K\n  %s\x1b[K\n", u.paint("96", "●"), u.paint("97;1", heading), u.paint("90", keys))
		for n, c := range clients {
			cur, dot := " ", "○"
			if n == pos {
				cur = u.paint("96", "›")
			}
			if active[c.id] {
				dot = u.paint("92", "●")
			}
			fmt.Fprintf(tty, "  %s %s  %s\x1b[K\n", cur, dot, label(c))
		}
		key := func(wait int) byte {
			if reader.Buffered() == 0 {
				count, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, wait)
				if errors.Is(err, unix.EINTR) {
					return 0
				}
				if err != nil {
					return 3
				}
				if count == 0 {
					return 0
				}
			}
			b, e := reader.ReadByte()
			if e != nil {
				return 3
			}
			return b
		}
		var b byte
		for b == 0 {
			select {
			case <-aborted:
				return nil, cancelled
			default:
			}
			b = key(250)
		}
		switch b {
		case 3, 4, 'q':
			return nil, cancelled
		case 27:
			if k := key(100); k != '[' && k != 'O' {
				return nil, cancelled
			}
			switch key(100) {
			case 'A':
				pos = (pos + len(clients) - 1) % len(clients)
			case 'B':
				pos = (pos + 1) % len(clients)
			}
		case ' ':
			id := clients[pos].id
			active[id] = !active[id]
		case 'a', 'A':
			on := len(selected()) < len(clients)
			for _, c := range clients {
				active[c.id] = on
			}
		case '\n', '\r':
			if ids := selected(); len(ids) > 0 {
				return ids, nil
			}
		}
		fmt.Fprintf(tty, "\x1b[%dA", len(clients)+2)
	}
}

func selectTransport(u ui) (string, error) {
	tty, e := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if e != nil {
		return "", e
	}
	defer tty.Close()
	fmt.Fprintf(u.out, "  %s\n  1. %s\n  2. %s\n  3. %s\n  > ", tr("transport"), tr("ipOnly"), tr("tcOnly"), tr("tcBoth"))
	line, e := bufio.NewReader(tty).ReadString('\n')
	if e != nil {
		return "", e
	}
	switch strings.TrimSpace(line) {
	case "", "1":
		return "ip", nil
	case "2":
		return "tailcat", nil
	case "3":
		return "both", nil
	default:
		return "", cancelled
	}
}
