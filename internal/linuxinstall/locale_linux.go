package linuxinstall

import (
	_ "embed"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"unicode"
)

//go:embed messages.json
var localeData []byte

var messages = func() map[string][]string {
	var m map[string][]string
	_ = json.Unmarshal(localeData, &m)
	return m
}()

func languageIndex(locale string) int {
	tag, _, _ := strings.Cut(locale, ".")
	tag, _, _ = strings.Cut(tag, "@")
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(tag, "_", "-")), "-")
	if parts[0] == "zh" && len(parts) > 1 && slices.Contains([]string{"hant", "tw", "mo", "hk", "cht"}, parts[1]) {
		return 2
	}
	return max(0, slices.Index(strings.Fields("en zh zh-tw ja ko de es fr pl pt ru vi ar"), parts[0]))
}

func installerLanguage() int {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(key); v != "" {
			return languageIndex(v)
		}
	}
	return 0
}

func tr(key string) string {
	row := messages[key]
	if i := installerLanguage(); i < len(row) && row[i] != "" {
		return row[i]
	}
	if len(row) > 0 {
		return row[0]
	}
	return key
}

// The cursor redraw assumes that every translated line fits one terminal row.
func displayCells(text string) int {
	width := 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Cf, r):
		case unicode.Is(unicode.Han, r), unicode.Is(unicode.Hangul, r), unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r), r >= 0xff01 && r <= 0xff60, r >= 0x3000 && r <= 0x303f:
			width += 2
		default:
			width++
		}
	}
	return width
}
