package updater

import "strings"

// Update channels understood by the updater. "off" only disables automatic
// checks; manual checks keep working on the latest channel.
const (
	ChannelOff    = "off"
	ChannelStable = "stable"
	ChannelBeta   = "beta"
	ChannelLatest = "latest"
)

// NormalizeChannel maps a stored / requested channel to a valid config value.
// Empty and unknown values fall back to "latest" so existing users keep the
// previous behavior.
func NormalizeChannel(channel string) string {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case ChannelOff:
		return ChannelOff
	case ChannelStable:
		return ChannelStable
	case ChannelBeta:
		return ChannelBeta
	}
	return ChannelLatest
}

// QueryChannel converts a configured channel into one the update backend
// understands. "off" is a local preference only, so manual checks query
// "latest" instead of sending an unknown channel upstream.
func QueryChannel(channel string) string {
	if normalized := NormalizeChannel(channel); normalized != ChannelOff {
		return normalized
	}
	return ChannelLatest
}
