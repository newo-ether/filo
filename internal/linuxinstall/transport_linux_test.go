package linuxinstall

import "testing"

func TestTransportUpgrade(t *testing.T) {
	p := layout{}
	for _, mode := range []string{"ip", "both", "tailcat"} {
		r, err := p.next(receipt{Worker: 7437, Bridge: 7438}, nil, options{Action: "install", Transport: mode})
		if err != nil || r.Transport != mode || (r.Bind == "127.0.0.1") != (mode == "tailcat") {
			t.Fatal("route changed")
		}
		next, err := p.next(r, nil, options{Action: "upgrade"})
		if err != nil || next.Transport != mode || next.Bind != r.Bind {
			t.Fatal("upgrade changed route")
		}
	}
	if _, err := p.next(receipt{}, nil, options{Action: "install", Transport: "tt"}); err == nil {
		t.Fatal("bad selection")
	}
}
