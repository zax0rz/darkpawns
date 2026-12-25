// Package contact provides the public website contact endpoint.
package contact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxBodyBytes            = 16 << 10
	expectedTurnstileAction = "contact"
)

type submission struct {
	Character string `json:"character"`
	Years     string `json:"years"`
	Email     string `json:"email"`
	Message   string `json:"message"`
	Website   string `json:"website"`
	Turnstile string `json:"turnstile"`
}

type verifier interface {
	Verify(context.Context, string, string) error
}

type sender interface {
	Send(submission) error
}

// Config holds the runtime delivery and Turnstile settings for the contact
// endpoint. Secrets stay in memory and are never returned to callers.
type Config struct {
	To                 string
	SMTPHost           string
	SMTPPort           int
	SMTPUser           string
	SMTPPassword       string
	TurnstileSiteKey   string
	TurnstileSecret    string
	TurnstileHostnames []string
}

// Handler validates and delivers public contact submissions.
type Handler struct {
	verify verifier
	send   sender
	limit  *rateLimiter
}

// New constructs a contact handler from explicit runtime configuration.
func New(cfg Config) (*Handler, error) {
	expectedHostnames := make(map[string]struct{}, len(cfg.TurnstileHostnames))
	for _, hostname := range cfg.TurnstileHostnames {
		if hostname = strings.TrimSpace(hostname); hostname != "" {
			expectedHostnames[hostname] = struct{}{}
		}
	}
	if cfg.To == "" || cfg.SMTPHost == "" || cfg.SMTPPort <= 0 || cfg.SMTPPort > 65535 || cfg.SMTPUser == "" || cfg.SMTPPassword == "" || cfg.TurnstileSecret == "" || len(expectedHostnames) == 0 {
		return nil, errors.New("contact delivery environment is incomplete")
	}
	recipient, err := mail.ParseAddress(cfg.To)
	if err != nil {
		return nil, fmt.Errorf("invalid CONTACT_TO: %w", err)
	}
	port := strconv.Itoa(cfg.SMTPPort)

	return &Handler{
		verify: &turnstileVerifier{
			secret: cfg.TurnstileSecret, expectedAction: expectedTurnstileAction,
			expectedHostnames: expectedHostnames, client: &http.Client{Timeout: 8 * time.Second},
		},
		send: &smtpSender{
			address: net.JoinHostPort(cfg.SMTPHost, port), host: cfg.SMTPHost, username: cfg.SMTPUser,
			password: cfg.SMTPPassword, from: cfg.SMTPUser, to: cfg.To, recipient: recipient.Address,
		},
		limit: newRateLimiter(5, time.Hour),
	}, nil
}

// DynamicHandler serves both runtime availability/Turnstile discovery (GET)
// and contact submissions (POST), allowing live reconfiguration when settings
// change without restarting the server.
type DynamicHandler struct {
	mu      sync.RWMutex
	handler *Handler
	siteKey string
	limit   *rateLimiter
}

// NewDynamicHandler creates an initially disabled reloadable contact handler.
func NewDynamicHandler() *DynamicHandler {
	return &DynamicHandler{
		limit: newRateLimiter(5, time.Hour),
	}
}

// Configure builds and swaps the active contact handler from cfg. If cfg is
// incomplete or invalid, the handler is disabled and the error is returned.
func (d *DynamicHandler) Configure(cfg Config) error {
	h, err := New(cfg)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		d.handler = nil
		d.siteKey = ""
		return err
	}
	h.limit = d.limit
	d.handler = h
	d.siteKey = strings.TrimSpace(cfg.TurnstileSiteKey)
	return nil
}

type configResponse struct {
	Configured       bool   `json:"configured"`
	TurnstileSiteKey string `json:"turnstile_site_key,omitempty"`
}

func (d *DynamicHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.RLock()
	h := d.handler
	siteKey := d.siteKey
	d.mu.RUnlock()

	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		resp := configResponse{Configured: h != nil}
		if h != nil {
			resp.TurnstileSiteKey = siteKey
		}
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			slog.Warn("contact config response write failed", "error", err)
		}
	case http.MethodPost:
		if h == nil {
			writeJSON(w, http.StatusServiceUnavailable, "Contact is temporarily unavailable.")
			return
		}
		h.ServeHTTP(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, "Use the contact form to send a message.")
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, "Use the contact form to send a message.")
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, "The contact form could not be read.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var form submission
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&form); err != nil {
		writeJSON(w, http.StatusBadRequest, "The contact form could not be read.")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, "The contact form could not be read.")
		return
	}

	if form.Website != "" {
		writeJSON(w, http.StatusOK, "Your message has been sent.")
		return
	}
	if message := validate(form); message != "" {
		writeJSON(w, http.StatusBadRequest, message)
		return
	}

	clientIP := remoteIP(r)
	// L2-031: the cheap local limiter runs before the external verification,
	// so unbounded requests cannot hammer the verifier.
	if !h.limit.Allow(clientIP, time.Now()) {
		writeJSON(w, http.StatusTooManyRequests, "Too many messages have been sent from this connection. Try again later.")
		return
	}
	if err := h.verify.Verify(r.Context(), form.Turnstile, clientIP); err != nil {
		writeJSON(w, http.StatusBadRequest, "The spam check did not pass. Please try again.")
		return
	}
	if err := h.send.Send(form); err != nil {
		slog.Error("contact delivery failed", "error", err)
		writeJSON(w, http.StatusBadGateway, "Your message could not be sent. Please try again later.")
		return
	}
	writeJSON(w, http.StatusOK, "Your message has been sent.")
}

func validate(form submission) string {
	form.Email = strings.TrimSpace(form.Email)
	form.Message = strings.TrimSpace(form.Message)
	if len(form.Character) > 80 || len(form.Years) > 80 || len(form.Email) > 254 || len(form.Message) > 4000 {
		return "One or more fields are too long."
	}
	if form.Email == "" || form.Message == "" || form.Turnstile == "" || len(form.Turnstile) > 2048 {
		return "A reply address, message, and completed spam check are required."
	}
	address, err := mail.ParseAddress(form.Email)
	if err != nil || address.Address != form.Email {
		return "Enter a valid reply address."
	}
	if len(form.Message) < 20 {
		return "The message needs a little more detail."
	}
	return ""
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	parsed := net.ParseIP(host)
	if parsed != nil && parsed.IsLoopback() {
		forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0])
		if net.ParseIP(forwarded) != nil {
			return forwarded
		}
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{"message": message}); err != nil {
		slog.Warn("contact response write failed", "error", err)
	}
}

type turnstileVerifier struct {
	secret            string
	expectedAction    string
	expectedHostnames map[string]struct{}
	client            *http.Client
}

type turnstileResult struct {
	Success  bool   `json:"success"`
	Action   string `json:"action"`
	Hostname string `json:"hostname"`
}

func (v *turnstileVerifier) accepts(result turnstileResult) bool {
	if !result.Success || result.Action != v.expectedAction {
		return false
	}
	_, allowed := v.expectedHostnames[result.Hostname]
	return allowed
}

func (v *turnstileVerifier) Verify(ctx context.Context, token, remoteIP string) error {
	values := url.Values{"secret": {v.secret}, "response": {token}, "remoteip": {remoteIP}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://challenges.cloudflare.com/turnstile/v0/siteverify", strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := v.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var result turnstileResult
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<10)).Decode(&result); err != nil {
		return err
	}
	if !v.accepts(result) {
		return errors.New("turnstile rejected submission")
	}
	return nil
}

type smtpSender struct {
	address, host, username, password, from, to string
	recipient                                   string
}

func (s *smtpSender) Send(form submission) error {
	subjectName := strings.NewReplacer("\r", " ", "\n", " ").Replace(strings.TrimSpace(form.Character))
	if subjectName == "" {
		subjectName = "website visitor"
	}
	body := fmt.Sprintf(
		"To: %s\r\nFrom: %s\r\nReply-To: %s\r\nSubject: Dark Pawns contact from %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\nCharacter: %s\r\nYears played: %s\r\nReply address: %s\r\n\r\n%s\r\n",
		s.to, s.from, form.Email, subjectName, form.Character, form.Years, form.Email, form.Message,
	)
	auth := smtp.PlainAuth("", s.username, s.password, s.host)
	return smtp.SendMail(s.address, auth, s.from, []string{s.recipient}, []byte(body))
}

type rateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	maxKeys int
	entries map[string][]time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return newRateLimiterWithCapacity(limit, window, 10_000)
}

func newRateLimiterWithCapacity(limit int, window time.Duration, maxKeys int) *rateLimiter {
	return &rateLimiter{
		limit:   limit,
		window:  window,
		maxKeys: maxKeys,
		entries: make(map[string][]time.Time),
	}
}

func (l *rateLimiter) Allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := now.Add(-l.window)
	if _, exists := l.entries[key]; !exists && len(l.entries) >= l.maxKeys {
		for k, stamps := range l.entries {
			hasActive := false
			for _, stamp := range stamps {
				if stamp.After(cutoff) {
					hasActive = true
					break
				}
			}
			if !hasActive {
				delete(l.entries, k)
			}
		}
		if len(l.entries) >= l.maxKeys {
			return false
		}
	}

	var kept []time.Time
	if existing, ok := l.entries[key]; ok {
		kept = existing[:0]
		for _, stamp := range existing {
			if stamp.After(cutoff) {
				kept = append(kept, stamp)
			}
		}
	}
	if len(kept) >= l.limit {
		l.entries[key] = kept
		return false
	}
	l.entries[key] = append(kept, now)
	return true
}
