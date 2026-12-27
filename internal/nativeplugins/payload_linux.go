package nativeplugins

import "embed"

//go:embed session-pipe.mjs opencode.mjs deepseek.mjs
var Files embed.FS
