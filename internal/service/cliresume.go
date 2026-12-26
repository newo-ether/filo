package service

import (
	"strconv"
	"strings"
	"time"
)

// Keep only the explicit UUID of a native 'codex resume <id>'. Do not
// record prompts, titles, remote credentials, option values or --last.
func cliResumeID(args []string) string {
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch arg {
		case "--remote", "--remote-auth-token-env", "--cd", "-C", "--profile", "-p", "--model", "-m":
			if len(args) == 0 {
				return ""
			}
			args = args[1:]
		case "--no-alt-screen":
		case "resume":
			if len(args) > 0 && uuidPattern.MatchString(args[0]) {
				return strings.ToLower(args[0])
			}
			return ""
		default:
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
