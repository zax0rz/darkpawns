package telnet

import (
	"log/slog"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// MSSPIdentity is what MSSP says about the server's operator rather than about
// the game. Directories publish it, so no value is built in: an empty field is
// left out of the reply, except Name and Description, which fall back to the
// game's own.
type MSSPIdentity struct {
	Name        string
	Description string
	Website     string
	Contact     string
	Discord     string
	Icon        string
	Location    string
}

const (
	defaultMSSPName        = "Dark Pawns"
	defaultMSSPDescription = "Dark Pawns is a dark-fantasy MUD first opened in September 1994, faithfully restored in Go from the surviving CircleMUD 3.0 C source and world files."
)

// msspIdentity is nil until SetMSSPIdentity runs; sendMSSP reads it.
var msspIdentity atomic.Pointer[MSSPIdentity]

// SetMSSPIdentity replaces the operator's MSSP details. A value that could
// break the subnegotiation frame is dropped with a warning: MSSP separates
// fields with control bytes, and telnet reserves 0xFF, which valid UTF-8 never
// contains.
func SetMSSPIdentity(id MSSPIdentity) {
	clean := func(field, value string) string {
		if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
			slog.Warn("MSSP field ignored: control characters or invalid UTF-8", "field", field)
			return ""
		}
		return value
	}
	id = MSSPIdentity{
		Name:        clean("NAME", id.Name),
		Description: clean("DESCRIPTION", id.Description),
		Website:     clean("WEBSITE", id.Website),
		Contact:     clean("CONTACT", id.Contact),
		Discord:     clean("DISCORD", id.Discord),
		Icon:        clean("ICON", id.Icon),
		Location:    clean("LOCATION", id.Location),
	}
	msspIdentity.Store(&id)
}

// currentMSSPIdentity returns the configured details with the game's own name
// and description filled in where the operator set none.
func currentMSSPIdentity() MSSPIdentity {
	var id MSSPIdentity
	if configured := msspIdentity.Load(); configured != nil {
		id = *configured
	}
	if id.Name == "" {
		id.Name = defaultMSSPName
	}
	if id.Description == "" {
		id.Description = defaultMSSPDescription
	}
	return id
}
