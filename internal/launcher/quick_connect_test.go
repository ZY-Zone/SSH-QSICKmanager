package launcher

import "testing"

func TestQuickConfigOptionsEmbedded(t *testing.T) {
	l := &Launcher{}
	options := l.QuickConfigOptions()
	if len(options) != 2 || options[0].ID != "maimai" || options[1].ID != "yunzai" {
		t.Fatalf("unexpected options: %+v", options)
	}
	profile, label, err := l.quickConfigOption("maimai")
	if err != nil || label != "麦麦" {
		t.Fatalf("maimai option: %+v %q %v", profile, label, err)
	}
	if profile["kind"] != "ws_server" || profile["port"] != float64(5154) ||
		profile["report_self_message"] != true {
		t.Fatalf("unexpected maimai profile: %#v", profile)
	}
}
