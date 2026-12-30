package service

import (
	"strconv"
	"strings"
	"time"
)

// Keep only the explicit UUID of a native 'codex resume <id>'. Do not
// record prompts, titles, remote credentials, option values or --last.
func cliResumeID(args []string) string {
	resume := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if cliArgWithValue(arg) {
			i++
			continue
		}
		if name, _, ok := strings.Cut(arg, "="); ok && cliArgWithValue(name) {
			continue
		}
		switch arg {
		case "--no-alt-screen", "--no-daemon", "--full-auto", "--dangerously-bypass-approvals-and-sandbox", "--search":
		case "--all":
			if !resume {
				return ""
			}
		case "resume":
			if resume {
				return ""
			}
			resume = true
		default:
			if resume && uuidPattern.MatchString(arg) {
				return strings.ToLower(arg)
			}
			return ""
		}
	}
	return ""
}

// Native resume does not touch the thread's update timestamp. Admit only its
// explicit, loaded same-workspace ID. A subsequent /new can replace that ID,
// but a recently touched pre-existing neighbour cannot take its place.
func cliTerminalCanOwn(process cliTUIProcess, thread cliDaemonThread) bool {
	if process.ResumeID != "" {
		if strings.EqualFold(process.ResumeID, thread.ID) {
			return true
		}
		return !thread.CreatedAt.IsZero() && thread.CreatedAt.After(process.Created)
	}
	return !process.Created.After(thread.UpdatedAt.Add(cliTUIDirectTolerance))
}

// Until the first message, Codex 0.180 reports both timestamps as the
// time of each read, including for old empty chats still held by the daemon.
// A v7 ID carries an immutable millisecond creation time. Never use an ID
// to infer when a nonempty thread was last updated.
func (thread *cliDaemonThread) stabilizeEmptyTimes() {
	if !thread.CreatedAt.Equal(thread.UpdatedAt) || !taskIDPattern.MatchString(thread.ID) || thread.ID[14] != '7' {
		return
	}
	ms, err := strconv.ParseInt(thread.ID[:8]+thread.ID[9:13], 16, 64)
	if err != nil || ms <= 0 {
		return
	}
	at := time.UnixMilli(ms)
	if at.After(thread.CreatedAt.Add(time.Second)) {
		return
	}
	thread.CreatedAt = at
	thread.UpdatedAt = at
}
