package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Genuine saved-clip creation for MCSP streams.
//
// The pre-existing emit-loop clip path sends a marker frame and reports the
// rolling GET /v1/streams/{id}/clip.mcast export as "ClipCreated"; a marker
// saves nothing. saveMUDcastClip instead performs the hub's real save:
//
//	POST /v1/streams/{streamID}/clips   {"title": "..."}
//
// The hub handler accepts only a title. Unknown fields are ignored, so a
// client-requested duration cannot select a slice today: the hub exports
// already-published frames (<= t_pub, i.e. generated at least the stream's
// effective delay ago), capped to its trailing no-VOD window (60s by
// default) unless the broadcaster consented to VOD retention, applies the
// current published mask, and refuses blacked-out or clips-disabled streams.
// That server-side behaviour is the consent boundary; this helper adds no
// credential, sends no marker, and never asks for unpublished frames.
//
// seconds is therefore local caller intent only: validated and bounded here,
// not transmitted. <=0 selects the 60s default matching the hub's default
// no-VOD window; >3600 is rejected before any request. Callers must not
// present seconds to a player as a guaranteed slice length or end point.
//
// Exactly one POST attempt is made (the endpoint is not idempotent: every
// accepted POST saves a new public clip). On success the returned string is
// the clip page URL constructed here from the caller-supplied hub URL and
// the validated clip ID; every URL in the hub response is discarded.

const (
	// mudcastClipTitleMaxRunes mirrors the hub's maxClipTitleLen.
	mudcastClipTitleMaxRunes = 200
	// mudcastClipDefaultSeconds is the local intent used when seconds <= 0.
	// It matches the hub's default trailing window for clips when the
	// broadcaster has not allowed VOD retention; it is not sent to the hub.
	mudcastClipDefaultSeconds = 60
	// mudcastClipMaxSeconds bounds the accepted caller intent. The hub does
	// not honour it on the wire today (see file comment).
	mudcastClipMaxSeconds = 3600
	// mudcastClipMaxStreamIDLen mirrors the hub's stream registration bound.
	mudcastClipMaxStreamIDLen = 256
	// mudcastClipMaxIDLen mirrors the hub's isValidClipID length bound.
	mudcastClipMaxIDLen = 64
	// mudcastClipMaxHubURLLen bounds the configured hub base URL and hence
	// the constructed result.
	mudcastClipMaxHubURLLen = 2048
	// mudcastClipMaxResponseBytes bounds the hub response read. A genuine
	// 201 body is a few hundred bytes; the hub caps request bodies at 64KiB.
	mudcastClipMaxResponseBytes = 64 << 10
	// mudcastClipRequestTimeout caps a call whose caller context has no
	// sooner deadline (the MCSP SDK's default HTTP timeout).
	mudcastClipRequestTimeout = 30 * time.Second
)

var (
	errMUDcastClipInvalidRequest  = errors.New("mudcast clip: invalid request")
	errMUDcastClipInvalidHubURL   = errors.New("mudcast clip: invalid hub URL")
	errMUDcastClipFailed          = errors.New("mudcast clip: request failed")
	errMUDcastClipInvalidResponse = errors.New("mudcast clip: invalid hub response")
)

// mudcastClipCreateRequest is the only body the hub's clip handler reads.
type mudcastClipCreateRequest struct {
	Title string `json:"title,omitempty"`
}

// mudcastClipCreateResponse keeps only the fields this helper inspects. The
// hub also returns clip_url, mcast_url, card_url and card_png_url; those
// server-supplied URLs are deliberately not decoded into the result.
type mudcastClipCreateResponse struct {
	ClipID  string                 `json:"clip_id"`
	Trimmed bool                   `json:"trimmed"`
	Record  *mudcastClipRecordPeek `json:"record,omitempty"`
}

type mudcastClipRecordPeek struct {
	ClipID     string `json:"clip_id"`
	DurationMS int64  `json:"duration_ms"`
	FrameCount int64  `json:"frame_count"`
}

// saveMUDcastClip saves one clip from a stream's already-published history
// and returns its clip page URL (hub base + "/clip/" + clip ID), built from
// the validated inputs rather than from URLs in the hub response.
//
// Errors are fixed strings plus, for a non-201 response, the numeric status
// code only. Hub response bodies, request URLs, and transport errors (which
// embed the request URL) are never propagated, so nothing private about the
// stream, hub, or caller reaches returned errors or log lines from here.
func saveMUDcastClip(ctx context.Context, hubURL, streamID, title string, seconds int) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if seconds < 0 || seconds > mudcastClipMaxSeconds {
		return "", errMUDcastClipInvalidRequest
	}
	if seconds == 0 {
		seconds = mudcastClipDefaultSeconds
	}

	base, err := mudcastClipBaseURL(hubURL)
	if err != nil {
		return "", err
	}
	id, err := mudcastClipStreamID(streamID)
	if err != nil {
		return "", err
	}

	body, err := json.Marshal(mudcastClipCreateRequest{Title: mudcastClipTitle(title)})
	if err != nil {
		return "", errMUDcastClipInvalidRequest
	}

	reqCtx, cancel := context.WithTimeout(ctx, mudcastClipRequestTimeout)
	defer cancel()

	endpoint := base + "/v1/streams/" + url.PathEscape(id) + "/clips"
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", errMUDcastClipInvalidRequest
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	// No Authorization, Cookie, or Origin header is ever set: clip creation
	// needs no credential (the hub handler does not read one and accepts an
	// absent Origin), and the pairing ingest token must not be sent here.

	client := &http.Client{
		Timeout: mudcastClipRequestTimeout,
		// A redirect must never replay the POST (or follow a hostile hub to
		// a second origin). ErrUseLastResponse surfaces 3xx as a status.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		if ctxErr := reqCtx.Err(); ctxErr != nil {
			return "", fmt.Errorf("mudcast clip: %w", ctxErr)
		}
		return "", errMUDcastClipFailed
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, mudcastClipMaxResponseBytes+1))
	if err != nil {
		return "", errMUDcastClipInvalidResponse
	}
	if len(raw) > mudcastClipMaxResponseBytes {
		return "", errMUDcastClipInvalidResponse
	}
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("mudcast clip: hub returned status %d", resp.StatusCode)
	}

	var created mudcastClipCreateResponse
	if err := json.Unmarshal(raw, &created); err != nil {
		return "", errMUDcastClipInvalidResponse
	}
	if !validMUDcastClipID(created.ClipID) {
		return "", errMUDcastClipInvalidResponse
	}
	if created.Record != nil {
		if (created.Record.ClipID != "" && created.Record.ClipID != created.ClipID) ||
			created.Record.DurationMS < 0 || created.Record.FrameCount < 0 {
			return "", errMUDcastClipInvalidResponse
		}
	}

	// Numbers and a boolean only: enough to spot a hub window that differs
	// from the caller's intent without logging stream or player details.
	var durationMS int64
	var frameCount int64
	if created.Record != nil {
		durationMS = created.Record.DurationMS
		frameCount = created.Record.FrameCount
	}
	slog.Debug("MUDcast clip saved",
		"requested_seconds", seconds,
		"trimmed", created.Trimmed,
		"duration_ms", durationMS,
		"frame_count", frameCount)

	return base + "/clip/" + created.ClipID, nil
}

// mudcastClipBaseURL validates hubURL and rebuilds a clean base: HTTPS
// anywhere, HTTP only to a loopback host (the MCSP SDK's rule). Userinfo,
// query, and fragment are rejected so credentials or tokens can never ride
// in the configured URL. A path prefix is preserved (callers append routes).
func mudcastClipBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > mudcastClipMaxHubURLLen {
		return "", errMUDcastClipInvalidHubURL
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", errMUDcastClipInvalidHubURL
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errMUDcastClipInvalidHubURL
	}
	host := u.Hostname()
	if host == "" {
		return "", errMUDcastClipInvalidHubURL
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !mudcastClipLoopbackHost(host) {
			return "", errMUDcastClipInvalidHubURL
		}
	default:
		return "", errMUDcastClipInvalidHubURL
	}
	prefix := strings.TrimRight(u.EscapedPath(), "/")
	if prefix != "" {
		for seg := range strings.SplitSeq(prefix, "/") {
			if seg == "." || seg == ".." {
				return "", errMUDcastClipInvalidHubURL
			}
		}
	}
	return scheme + "://" + u.Host + prefix, nil
}

func mudcastClipLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// mudcastClipStreamID trims and bounds a stream ID. Slashes and dot segments
// are rejected so a hostile or garbled ID can never escape the
// /v1/streams/{id}/clips route; the caller-visible value is PathEscaped.
func mudcastClipStreamID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" || len(id) > mudcastClipMaxStreamIDLen || id == "." || id == ".." {
		return "", errMUDcastClipInvalidRequest
	}
	for _, r := range id {
		if unicode.IsControl(r) || unicode.IsSpace(r) || r == '/' || r == '\\' {
			return "", errMUDcastClipInvalidRequest
		}
	}
	return id, nil
}

// mudcastClipTitle mirrors the hub's pairing-text sanitizer: trim, drop
// control and bidi-override runes, cap at the hub's 200-rune title bound.
// The hub sanitizes again on receipt; this keeps the request body bounded.
func mudcastClipTitle(title string) string {
	s := strings.ToValidUTF8(title, "")
	var b strings.Builder
	b.Grow(len(s))
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			continue
		}
		if n >= mudcastClipTitleMaxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// validMUDcastClipID mirrors the hub's isValidClipID (1-64 bytes of
// [A-Za-z0-9_-]). The hub currently issues 12 lowercase hex chars; accepting
// the hub's wider valid set still guarantees the ID cannot smuggle a scheme,
// slash, dot segment, or query into the constructed result URL.
func validMUDcastClipID(id string) bool {
	if len(id) == 0 || len(id) > mudcastClipMaxIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return false
		}
	}
	return true
}
