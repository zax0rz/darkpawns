package main

import (
	"testing"

	"github.com/zax0rz/darkpawns/pkg/telnet"
)

func TestMSSPIdentityFromEnv(t *testing.T) {
	for _, name := range []string{"NAME", "DESCRIPTION", "WEBSITE", "CONTACT", "DISCORD", "ICON", "LOCATION"} {
		t.Setenv("DP_MSSP_"+name, "")
	}
	t.Setenv("DP_DISCORD_INVITE_URL", "")
	if got := msspIdentityFromEnv(); got != (telnet.MSSPIdentity{}) {
		t.Fatalf("unset environment = %+v, want no operator details", got)
	}

	t.Setenv("DP_DISCORD_INVITE_URL", "https://example.invalid/gmcp")
	if got := msspIdentityFromEnv().Discord; got != "https://example.invalid/gmcp" {
		t.Fatalf("Discord = %q, want the GMCP invite when DP_MSSP_DISCORD is unset", got)
	}

	t.Setenv("DP_MSSP_NAME", "name")
	t.Setenv("DP_MSSP_DESCRIPTION", "description")
	t.Setenv("DP_MSSP_WEBSITE", "website")
	t.Setenv("DP_MSSP_CONTACT", "contact")
	t.Setenv("DP_MSSP_DISCORD", "discord")
	t.Setenv("DP_MSSP_ICON", "icon")
	t.Setenv("DP_MSSP_LOCATION", "location")
	want := telnet.MSSPIdentity{
		Name: "name", Description: "description", Website: "website",
		Contact: "contact", Discord: "discord", Icon: "icon", Location: "location",
	}
	if got := msspIdentityFromEnv(); got != want {
		t.Fatalf("identity = %+v, want %+v", got, want)
	}
}
