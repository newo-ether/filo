package mod

import "embed"

//go:embed .claude-plugin/plugin.json hooks/hooks.json hooks/register.js hooks/desktop.mjs hooks/steering.mjs hooks/desktop-tools.mjs
var Files embed.FS
