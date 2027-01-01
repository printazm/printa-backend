package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	appMiddleware "github.com/georgemunganga/printa-backend/internal/middleware"
)

// Preferences are a user's delivery choices. The in-app inbox always receives
// notifications; these toggles control email/SMS and which kinds are emailed.
type Preferences struct {
	EmailNotifications bool `json:"email_notifications"`
	SMSNotifications   bool `json:"sms_notifications"`
	OrderUpdates       bool `json:"order_updates"`
	MessageUpdates     bool `json:"message_updates"`
	PaymentUpdates     bool `json:"payment_updates"`
	StockAlerts        bool `json:"stock_alerts"`
	Promotions         bool `json:"promotions"`
}

// DefaultPreferences applies to users who never saved preferences.
func DefaultPreferences() Preferences {
	return Preferences{
		EmailNotifications: true,
		OrderUpdates:       true,
		MessageUpdates:     true,
		PaymentUpdates:     true,
		StockAlerts:        true,
	}
}

// PreferencesStore persists Preferences per user.
type PreferencesStore struct{ db *sql.DB }

func NewPreferencesStore(db *sql.DB) *PreferencesStore { return &PreferencesStore{db: db} }

// Get returns the saved preferences merged over the defaults.
func (s *PreferencesStore) Get(ctx context.Context, userID string) (Preferences, error) {
	prefs := DefaultPreferences()
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT preferences FROM user_notification_preferences WHERE user_id = $1`, userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return prefs, nil
	}
	if err != nil {
		return prefs, err
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &prefs)
	}
	return prefs, nil
}

// Save stores the complete preferences for a user.
func (s *PreferencesStore) Save(ctx context.Context, userID string, prefs Preferences) error {
	raw, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO user_notification_preferences (user_id, preferences, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (user_id) DO UPDATE SET preferences = EXCLUDED.preferences, updated_at = NOW()`,
		userID, raw)
	return err
}

// WithPreferences enables GET/PUT /api/v1/notifications/preferences.
func (h *Handler) WithPreferences(store *PreferencesStore) *Handler {
	h.prefs = store
	return h
}

func (h *Handler) getPreferences(w http.ResponseWriter, r *http.Request) {
	prefs, err := h.prefs.Get(r.Context(), appMiddleware.GetUserID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to load notification preferences")
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}

func (h *Handler) savePreferences(w http.ResponseWriter, r *http.Request) {
	// Start from the current values so a partial update keeps other toggles.
	prefs, err := h.prefs.Get(r.Context(), appMiddleware.GetUserID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to load notification preferences")
		return
	}
	if err := json.NewDecoder(r.Body).Decode(&prefs); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := h.prefs.Save(r.Context(), appMiddleware.GetUserID(r), prefs); err != nil {
		writeError(w, http.StatusInternalServerError, "unable to save notification preferences")
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}
