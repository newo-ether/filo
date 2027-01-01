package linuxinstall

import (
	"bytes"
	"strings"
	"testing"
)

func TestInstallerLanguages(t *testing.T) {
	locales := strings.Fields("en_US zh_CN zh-Hant-HK ja_JP ko_KR de_AT es_419 fr_CA pl_PL pt_BR ru_RU vi_VN ar_EG")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	for i, name := range locales {
		t.Setenv("LANG", name+".UTF-8")
		if installerLanguage() != i {
			t.Fatal(name)
		}
		for key, row := range messages {
			if len(row) != len(locales) || tr(key) == "" || tr(key) != row[i] {
				t.Fatal(name, key)
			}
		}
		var out bytes.Buffer
		u := ui{&out, i%2 == 0}
		u.banner()
		u.step(1, tr("account"))
		if len(messages) == 0 || !strings.Contains(out.String(), tr("bridge")) || !strings.Contains(out.String(), tr("account")) {
			t.Fatal(name, out.String())
		}
	}
	t.Setenv("LC_MESSAGES", "zh_TW@variant")
	if tr("complete") != "安裝完成" {
		t.Fatal("LC_MESSAGES must override LANG")
	}
	t.Setenv("LC_ALL", "C.UTF-8")
	if installerLanguage() != 0 || languageIndex("it_IT") != 0 || languageIndex("zh-Hans-HK") != 1 || displayCells("文件A") != 5 {
		t.Fatal("locale fallback or width")
	}
}
