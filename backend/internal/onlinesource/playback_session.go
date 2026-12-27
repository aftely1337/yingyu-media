package onlinesource

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const renewableSessionTTL = 8 * time.Hour

type playbackState struct {
	auth    *MediaAuth
	headers http.Header
	expires time.Time
	refresh func(context.Context) (PlayResult, error)
}

func (s *Session) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Session) expiredLocked(now time.Time) bool {
	return now.After(s.ExpiresAt) ||
		(s.current.refresh != nil && now.Sub(s.lastAccess) > sessionTTL)
}

func (s *Session) touch(now time.Time) bool {
	s.playMu.Lock()
	defer s.playMu.Unlock()
	if s.expiredLocked(now) {
		return false
	}
	s.lastAccess = now
	return true
}

func (s *Session) expired(now time.Time) bool {
	s.playMu.Lock()
	defer s.playMu.Unlock()
	return s.expiredLocked(now)
}

// playback returns one immutable request snapshot; only the refresh leader
// changes it, while waiters retain their own cancellation deadlines.
func (s *Session) playback(ctx context.Context) (playbackState, error) {
	for {
		s.playMu.Lock()
		state := s.current
		if state.refresh == nil {
			s.playMu.Unlock()
			if state.headers == nil {
				state.headers = s.Headers
				state.auth = s.mediaAuth
			}
			return state, nil
		}
		now := s.clock()
		if s.expiredLocked(now) {
			s.playMu.Unlock()
			return playbackState{}, errors.New("播放会话已过期，请重新播放")
		}
		s.lastAccess = now
		if state.expires.After(now.Add(10 * time.Second)) {
			s.playMu.Unlock()
			return state, nil
		}
		if waiting := s.refreshDone; waiting != nil {
			s.playMu.Unlock()
			select {
			case <-ctx.Done():
				return playbackState{}, ctx.Err()
			case <-waiting:
				continue
			}
		}
		if now.Before(s.retryAt) {
			s.playMu.Unlock()
			if state.expires.After(now) {
				return state, nil
			}
			return playbackState{}, errors.New("在线源媒体续期失败，请稍后重试")
		}
		done := make(chan struct{})
		s.refreshDone = done
		s.playMu.Unlock()

		refreshCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		result, err := state.refresh(refreshCtx)
		cancel()
		var fresh playbackState
		if err == nil {
			fresh, err = s.refreshedState(result)
		}
		s.playMu.Lock()
		if err == nil {
			if fresh.refresh == nil {
				fresh.refresh = state.refresh
			}
			s.current = fresh
			s.retryAt = time.Time{}
		} else if ctx.Err() == nil {
			s.retryAt = s.clock().Add(2 * time.Second)
		}
		s.refreshDone = nil
		close(done)
		now = s.clock()
		s.playMu.Unlock()
		if ctx.Err() != nil {
			return playbackState{}, ctx.Err()
		}
		if err == nil {
			return fresh, nil
		}
		if state.expires.After(now) {
			return state, nil
		}
		// Callback errors can contain source credentials or signed URLs.
		return playbackState{}, errors.New("在线源媒体续期失败，请稍后重试")
	}
}

func (s *Session) refreshedState(result PlayResult) (playbackState, error) {
	invalid := errors.New("在线源媒体续期数据无效")
	target, err := url.Parse(strings.TrimSpace(result.URL))
	if err != nil || validateRelayURL(target) != nil {
		return playbackState{}, invalid
	}
	auth, err := validateMediaAuth(result.MediaAuth, target, result.Kind)
	if err != nil || !sameAuthScope(s.mediaAuth, auth) ||
		auth.strip(target.String()) != s.Upstream ||
		!time.Unix(result.ExpiresAt, 0).After(s.clock().Add(10*time.Second)) {
		return playbackState{}, invalid
	}
	return playbackState{
		auth: auth, headers: toHeader(result.Headers),
		expires: time.Unix(result.ExpiresAt, 0), refresh: result.Refresh,
	}, nil
}

func (s *Session) rejectAuth(auth *MediaAuth, cooldown bool) {
	s.playMu.Lock()
	defer s.playMu.Unlock()
	if s.current.auth != auth {
		return
	}
	s.current.expires = time.Time{}
	if cooldown {
		s.retryAt = s.clock().Add(2 * time.Second)
	}
}

func sameAuthScope(initial, fresh *MediaAuth) bool {
	if initial == nil || fresh == nil || initial.Origin != fresh.Origin ||
		initial.PathPrefix != fresh.PathPrefix || len(initial.Query) != len(fresh.Query) {
		return false
	}
	for key := range initial.Query {
		if _, ok := fresh.Query[key]; !ok {
			return false
		}
	}
	return true
}
