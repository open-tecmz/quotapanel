package updater

import "testing"

func TestNormalizeChannel(t *testing.T) {
	cases := map[string]string{
		"":         ChannelLatest,
		"latest":   ChannelLatest,
		" LTS ":    ChannelLatest,
		"stable":   ChannelStable,
		"BETA":     ChannelBeta,
		"off":      ChannelOff,
		"disabled": ChannelLatest,
	}
	for input, want := range cases {
		if got := NormalizeChannel(input); got != want {
			t.Errorf("NormalizeChannel(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestQueryChannel(t *testing.T) {
	if got := QueryChannel("off"); got != ChannelLatest {
		t.Errorf("QueryChannel(off) = %q, want latest (manual checks still work)", got)
	}
	if got := QueryChannel("stable"); got != ChannelStable {
		t.Errorf("QueryChannel(stable) = %q", got)
	}
}
