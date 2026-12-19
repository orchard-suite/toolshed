package intune

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/orchard-suite/toolshed/internal/shed"
)

// backgroundServices is the profile that approves a pack's services as
// background items, the way an endpoint agent's vendor approves its own:
// a com.apple.servicemanagement payload with a rule for each service's
// LaunchAgent label and the Team ID that signs it. Without it, newer
// macOS loads the LaunchAgent and then refuses to spawn its program,
// "Unable to verify trusted spawn".
func backgroundServices(name, pack string, services []shed.MacService, groups []string) Object {
	var rules strings.Builder
	teams := map[string]bool{}
	for _, m := range services {
		rules.WriteString(rule("Label", m.Label))
		if !teams[m.Team] {
			teams[m.Team] = true
			rules.WriteString(rule("TeamIdentifier", m.Team))
		}
	}
	id := "toolshed." + slug(pack) + ".background"
	profile := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
<key>PayloadUUID</key><string>` + stableUUID(id) + `</string>
<key>PayloadType</key><string>Configuration</string>
<key>PayloadIdentifier</key><string>` + escape(id) + `</string>
<key>PayloadDisplayName</key><string>` + escape(name) + `</string>
<key>PayloadVersion</key><integer>1</integer>
<key>PayloadScope</key><string>System</string>
<key>PayloadContent</key>
<array>
<dict>
<key>PayloadUUID</key><string>` + stableUUID(id+".servicemanagement") + `</string>
<key>PayloadType</key><string>com.apple.servicemanagement</string>
<key>PayloadIdentifier</key><string>` + escape(id) + `.servicemanagement</string>
<key>PayloadDisplayName</key><string>Background services</string>
<key>PayloadVersion</key><integer>1</integer>
<key>Rules</key>
<array>
` + rules.String() + `</array>
</dict>
</array>
</dict>
</plist>
`
	return Object{
		Collection: Configurations,
		Name:       name,
		Body: map[string]any{
			"@odata.type":       "#microsoft.graph.macOSCustomConfiguration",
			"payloadName":       name,
			"payloadFileName":   "toolshed-background.mobileconfig",
			"payload":           base64.StdEncoding.EncodeToString([]byte(profile)),
			"deploymentChannel": "deviceChannel",
		},
		Groups: groups,
	}
}

func rule(kind, value string) string {
	return "<dict><key>RuleType</key><string>" + kind + "</string><key>RuleValue</key><string>" + escape(value) + "</string></dict>\n"
}

// stableUUID is a UUID that names the same thing in every render, so a
// render that did not change does not change the profile.
func stableUUID(s string) string {
	h := sha256.Sum256([]byte(s))
	h[6] = h[6]&0x0f | 0x50
	h[8] = h[8]&0x3f | 0x80
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16]))
}

func slug(s string) string {
	return strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return '-'
	}, s), "-")
}
