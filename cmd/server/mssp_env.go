package main

import (
	"cmp"
	"os"

	"github.com/zax0rz/darkpawns/pkg/telnet"
)

// msspIdentityFromEnv reads the operator's MSSP details. On a portable
// instance these come only from instance.json's server_env allow-list. The
// Discord field falls back to the invite already offered over GMCP.
func msspIdentityFromEnv() telnet.MSSPIdentity {
	return telnet.MSSPIdentity{
		Name:        os.Getenv("DP_MSSP_NAME"),
		Description: os.Getenv("DP_MSSP_DESCRIPTION"),
		Website:     os.Getenv("DP_MSSP_WEBSITE"),
		Contact:     os.Getenv("DP_MSSP_CONTACT"),
		Discord:     cmp.Or(os.Getenv("DP_MSSP_DISCORD"), os.Getenv("DP_DISCORD_INVITE_URL")),
		Icon:        os.Getenv("DP_MSSP_ICON"),
		Location:    os.Getenv("DP_MSSP_LOCATION"),
	}
}
