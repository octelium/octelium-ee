// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package notificationman

import (
	"context"
	"sync"
	"time"

	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/pkg/grpcerr"
	"go.uber.org/zap"
)

const (
	actorCacheTTL     = 60 * time.Second
	actorCacheMaxSize = 10000
	actorTimeout      = 5 * time.Second
)

type actorCacheEntry struct {
	userRef   *metav1.ObjectReference
	groups    []string
	expiresAt time.Time
}

type actorCache struct {
	s        *Server
	mu       sync.Mutex
	sessions map[string]*actorCacheEntry
	users    map[string]*actorCacheEntry
}

func newActorCache(s *Server) *actorCache {
	return &actorCache{
		s:        s,
		sessions: make(map[string]*actorCacheEntry),
		users:    make(map[string]*actorCacheEntry),
	}
}

func (c *actorCache) get(m map[string]*actorCacheEntry, key string) (*actorCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ret, ok := m[key]
	if !ok || c.s.now().After(ret.expiresAt) {
		return nil, false
	}

	return ret, true
}

func (c *actorCache) set(m map[string]*actorCacheEntry, key string, entry *actorCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(m) >= actorCacheMaxSize {
		now := c.s.now()
		for k, v := range m {
			if now.After(v.expiresAt) {
				delete(m, k)
			}
		}
		if len(m) >= actorCacheMaxSize {
			clear(m)
		}
	}

	entry.expiresAt = c.s.now().Add(actorCacheTTL)
	m[key] = entry
}

func (c *actorCache) getSessionUserRef(ctx context.Context,
	sessionRef *metav1.ObjectReference) (*metav1.ObjectReference, error) {
	if sessionRef.GetUid() == "" {
		return nil, nil
	}

	if entry, ok := c.get(c.sessions, sessionRef.Uid); ok {
		return entry.userRef, nil
	}

	ctx, cancel := context.WithTimeout(ctx, actorTimeout)
	defer cancel()

	sess, err := c.s.octeliumC.CoreC().GetSession(ctx, &rmetav1.GetOptions{Uid: sessionRef.Uid})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			c.set(c.sessions, sessionRef.Uid, &actorCacheEntry{})
			return nil, nil
		}
		zap.L().Debug("Could not get actor Session", zap.Error(err))
		return nil, err
	}

	userRef := sess.GetStatus().GetUserRef()
	c.set(c.sessions, sessionRef.Uid, &actorCacheEntry{userRef: userRef})

	return userRef, nil
}

func (c *actorCache) getUserGroups(ctx context.Context, userUID string) ([]string, error) {
	if entry, ok := c.get(c.users, userUID); ok {
		return entry.groups, nil
	}

	ctx, cancel := context.WithTimeout(ctx, actorTimeout)
	defer cancel()

	usr, err := c.s.octeliumC.CoreC().GetUser(ctx, &rmetav1.GetOptions{Uid: userUID})
	if err != nil {
		if grpcerr.IsNotFound(err) {
			c.set(c.users, userUID, &actorCacheEntry{})
			return nil, nil
		}
		return nil, err
	}

	groups := usr.GetSpec().GetGroups()
	c.set(c.users, userUID, &actorCacheEntry{groups: groups})

	return groups, nil
}
