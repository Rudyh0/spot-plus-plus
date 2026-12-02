// Package version holds build information, set with -ldflags at build time.
package version

import "strings"

var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
	// Repo is the GitHub repository the builds come from.
	Repo = "Rudyh0/spot-plus-plus"
)

// Release channels.
const (
	ChannelStable = "stable" // release tags such as v1.2.0
	ChannelBeta   = "beta"   // pre-release tags such as v1.3.0-beta.1
	ChannelDev    = "dev"    // builds of the dev branch
)

// Channel derives the release channel from the version.
func Channel() string {
	if strings.HasPrefix(Version, "v") && len(Version) > 1 && Version[1] >= '0' && Version[1] <= '9' {
		if strings.Contains(Version, "-") {
			return ChannelBeta
		}
		return ChannelStable
	}
	return ChannelDev
}

// String returns a one-line description of the build.
func String() string {
	c := Commit
	if len(c) > 7 {
		c = c[:7]
	}
	return Version + " (" + c + ", " + Date + ")"
}
