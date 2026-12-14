package webapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	ErrMissingInitData = errors.New("webapp: missing initData")
	ErrInvalidHash     = errors.New("webapp: invalid initData signature")
	ErrExpiredInitData = errors.New("webapp: expired initData")
)

// InitUser is the Telegram WebAppUser JSON payload embedded in initData.
type InitUser struct {
	ID           int64  `json:"id"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name,omitempty"`
	Username     string `json:"username,omitempty"`
	LanguageCode string `json:"language_code,omitempty"`
	IsPremium    bool   `json:"is_premium,omitempty"`
}

// ValidatedInitData holds verified Telegram Mini App launch parameters.
type ValidatedInitData struct {
	QueryID  string
	AuthDate time.Time
	User     InitUser
	Raw      url.Values
}

// ValidateInitData verifies Telegram WebApp initData per
// https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app.
func ValidateInitData(raw, botToken string, maxAge time.Duration, now time.Time) (ValidatedInitData, error) {
	if strings.TrimSpace(raw) == "" || botToken == "" {
		return ValidatedInitData{}, ErrMissingInitData
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return ValidatedInitData{}, ErrInvalidHash
	}
	gotHash := vals.Get("hash")
	if gotHash == "" {
		return ValidatedInitData{}, ErrInvalidHash
	}

	keys := make([]string, 0, len(vals))
	for k := range vals {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var dcs strings.Builder
	for i, k := range keys {
		if i > 0 {
			dcs.WriteByte('\n')
		}
		dcs.WriteString(k)
		dcs.WriteByte('=')
		dcs.WriteString(vals.Get(k))
	}

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	secretKey := secretMAC.Sum(nil)

	checkMAC := hmac.New(sha256.New, secretKey)
	checkMAC.Write([]byte(dcs.String()))
	expectedHash := hex.EncodeToString(checkMAC.Sum(nil))

	if !hmac.Equal([]byte(strings.ToLower(gotHash)), []byte(expectedHash)) {
		return ValidatedInitData{}, ErrInvalidHash
	}

	authSec, err := strconv.ParseInt(vals.Get("auth_date"), 10, 64)
	if err != nil || authSec <= 0 {
		return ValidatedInitData{}, ErrInvalidHash
	}
	authTime := time.Unix(authSec, 0).UTC()
	if maxAge > 0 && now.Sub(authTime) > maxAge {
		return ValidatedInitData{}, ErrExpiredInitData
	}

	var u InitUser
	if userJSON := vals.Get("user"); userJSON != "" {
		if err := json.Unmarshal([]byte(userJSON), &u); err != nil {
			return ValidatedInitData{}, ErrInvalidHash
		}
	}

	return ValidatedInitData{
		QueryID:  vals.Get("query_id"),
		AuthDate: authTime,
		User:     u,
		Raw:      vals,
	}, nil
}
