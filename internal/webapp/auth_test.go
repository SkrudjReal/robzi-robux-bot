package webapp_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/webapp"
)

func signInitData(params map[string]string, token string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	vals := url.Values{}
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(k + "=" + params[k])
		vals.Set(k, params[k])
	}
	sMAC := hmac.New(sha256.New, []byte("WebAppData"))
	sMAC.Write([]byte(token))
	cMAC := hmac.New(sha256.New, sMAC.Sum(nil))
	cMAC.Write([]byte(b.String()))
	vals.Set("hash", hex.EncodeToString(cMAC.Sum(nil)))
	return vals.Encode()
}

func TestValidateInitData(t *testing.T) {
	const token = "123456:TEST_TOKEN_SECRET"
	now := time.Unix(1760000100, 0).UTC()

	raw := signInitData(map[string]string{
		"auth_date": strconv.FormatInt(now.Unix()-30, 10),
		"query_id":  "AAEAAAE",
		"user":      `{"id":42,"first_name":"Alice","username":"alice","is_premium":true}`,
	}, token)

	got, err := webapp.ValidateInitData(raw, token, time.Hour, now)
	if err != nil {
		t.Fatalf("expected valid initData, got err=%v", err)
	}
	if got.User.ID != 42 || !got.User.IsPremium {
		t.Fatalf("unexpected user: %+v", got.User)
	}

	if _, err := webapp.ValidateInitData(raw, "123456:WRONG", time.Hour, now); !errors.Is(err, webapp.ErrInvalidHash) {
		t.Fatalf("expected ErrInvalidHash, got %v", err)
	}

	if _, err := webapp.ValidateInitData(raw, token, 10*time.Second, now); !errors.Is(err, webapp.ErrExpiredInitData) {
		t.Fatalf("expected ErrExpiredInitData, got %v", err)
	}
}
