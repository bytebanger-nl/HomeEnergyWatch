package weather

import (
	"context"
	"errors"
	"strings"
	"time"
)

// kdpKeySetting is the store key of the KNMI Data Platform key, stored
// encrypted (store.SaveSecretSetting) and never returned by the API.
const kdpKeySetting = "knmi_kdp_key"

// KDPKey returns the KNMI Data Platform key; "" when none is set.
func (s *Service) KDPKey(ctx context.Context) string {
	if s == nil || s.Store == nil {
		return ""
	}
	k, _ := s.Store.SecretSetting(ctx, kdpKeySetting)
	return k
}

// HasKDPKey reports whether a KNMI Data Platform key is set.
func (s *Service) HasKDPKey(ctx context.Context) bool { return s.KDPKey(ctx) != "" }

// ErrBadKey: the key is not a plausible KNMI Data Platform key.
var ErrBadKey = errors.New("ongeldige sleutel: zonder spaties, hoogstens 1000 tekens")

// SetKDPKey stores the KNMI Data Platform key ("" removes it) and makes
// the days and hours be fetched again with it.
func (s *Service) SetKDPKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if len(key) > 1000 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return ErrBadKey
	}
	if err := s.Store.SaveSecretSetting(ctx, kdpKeySetting, key); err != nil {
		return err
	}
	s.seed(ctx)
	s.live.mu.Lock()
	s.live.hours.next, s.live.hours.failures, s.live.hours.capped = time.Time{}, 0, false
	s.live.mu.Unlock()
	s.saveJob(ctx, jobHours)
	s.Kick()
	return nil
}
