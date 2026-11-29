// Package turnpush sends best-effort reminders for committed human drafts.
package turnpush

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	db      *pgxpool.Pool
	options webpush.Options
	queue   chan handoff
}

type handoff struct {
	roomID   string
	revision int
	seat     int
	started  time.Time
}

func New(db *pgxpool.Pool, privateKey, contact string) (*Service, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(privateKey)
	if err != nil {
		return nil, errors.New("invalid VAPID private key")
	}
	key, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		return nil, errors.New("invalid VAPID private key")
	}
	address := strings.TrimPrefix(contact, "mailto:")
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address || parsed.Name != "" {
		return nil, errors.New("WEB_PUSH_CONTACT must contain a contact email address")
	}
	return &Service{db: db, queue: make(chan handoff, 64), options: webpush.Options{
		VAPIDPrivateKey: privateKey, VAPIDPublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
		Subscriber: address, TTL: 120, Urgency: webpush.UrgencyNormal,
		HTTPClient: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}}, nil
}

func (s *Service) PublicKey() string {
	if s == nil {
		return ""
	}
	return s.options.VAPIDPublicKey
}

// Only browser push services may receive requests. Do not follow provider
// redirects or accept a port, credentials or a user-supplied delivery host.
func validEndpoint(endpoint string) bool {
	if len(endpoint) > 2048 {
		return false
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || len(u.Path) <= 1 {
		return false
	}
	host := u.Host
	return host == "web.push.apple.com" || strings.HasSuffix(host, ".push.apple.com") ||
		host == "fcm.googleapis.com" || host == "updates.push.services.mozilla.com" ||
		host == "updates-autopush.prod.mozaws.net"
}

type Subscription = webpush.Subscription

func ValidSubscription(sub Subscription) bool {
	if !validEndpoint(sub.Endpoint) {
		return false
	}
	pub, err := base64.RawURLEncoding.Strict().DecodeString(sub.Keys.P256dh)
	if err != nil {
		return false
	}
	if _, err := ecdh.P256().NewPublicKey(pub); err != nil {
		return false
	}
	auth, err := base64.RawURLEncoding.Strict().DecodeString(sub.Keys.Auth)
	return err == nil && len(auth) == 16
}

// PlayMove has committed before this call. The room lock and required revision
// admit one winning request. No other operation, including reads, queues work.
func (s *Service) AfterMove(room database.Room, started time.Time) {
	if s == nil || room.Game == nil || room.Game.Finished || room.Game.Turn == room.YourSeat ||
		len(room.Seats) != 2 || room.Seats[0].IsBot || room.Seats[1].IsBot {
		return
	}
	select {
	case s.queue <- handoff{room.ID, room.Game.Revision, room.Game.Turn, started}:
	default:
		slog.Warn("turn alert queue full")
	}
}

func (s *Service) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-s.queue:
			s.deliver(ctx, event)
		}
	}
}

func (s *Service) deliver(parent context.Context, event handoff) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	var sub Subscription
	var payload struct {
		Room    string `json:"room"`
		Variant int    `json:"variant"`
	}
	// Recheck revision, seat, opt-in and session expiry immediately before
	// delivery. A turn that has already passed needs no reminder.
	err := s.db.QueryRow(ctx, `
        SELECT r.slug, r.variant, sub.endpoint, sub.p256dh, sub.auth
        FROM rooms r JOIN room_seats seat ON seat.room_id = r.id
        JOIN sessions s ON s.player_id = seat.player_id
        JOIN turn_subscriptions sub ON sub.session_hash = s.token_hash
        WHERE r.id = $1 AND r.game_revision = $2 AND seat.number = $3
          AND NOT seat.is_bot AND s.expires_at > now() AND sub.enabled_at <= $4`,
		event.roomID, event.revision, event.seat, event.started).Scan(&payload.Room, &payload.Variant, &sub.Endpoint, &sub.Keys.P256dh, &sub.Keys.Auth)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		slog.Warn("turn alert subscription lookup failed")
		return
	}
	if !ValidSubscription(sub) {
		return
	}
	body, _ := json.Marshal(payload)
	resp, err := webpush.SendNotificationWithContext(ctx, body, &sub, &s.options)
	if err != nil {
		slog.Warn("turn alert transport failed")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound {
		_, err = s.db.Exec(ctx, "DELETE FROM turn_subscriptions WHERE endpoint = $1 AND enabled_at <= $2", sub.Endpoint, event.started)
		if err != nil {
			slog.Warn("expired turn alert subscription cleanup failed")
		}
	} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		slog.Warn("turn alert provider declined delivery", "status", resp.StatusCode)
	}
}
