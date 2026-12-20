package engine

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"slimchat/internal/model"
)

// ErrNoAvatar: the person or group has no picture, or hides it from us.
var ErrNoAvatar = errors.New("no profile picture")

const (
	avatarFresh   = 3 * 24 * time.Hour // re-check pictures every few days
	noAvatarFresh = 24 * time.Hour     // and "no picture" once a day
)

// avatarCache keeps profile pictures on disk. Requests are few and slow on
// purpose (2 at a time) so opening a big group never looks like scraping.
type avatarCache struct {
	dir   string
	fetch func(ctx context.Context, jid types.JID, big bool) (url string, err error) // "" + ErrNoAvatar when none
	get   func(ctx context.Context, url string) (io.ReadCloser, error)

	sem      chan struct{}
	mu       sync.Mutex
	inflight map[string]chan struct{}
}

func newAvatarCache(dir string) *avatarCache {
	return &avatarCache{dir: dir, sem: make(chan struct{}, 2), inflight: map[string]chan struct{}{},
		get: func(ctx context.Context, url string) (io.ReadCloser, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return nil, err
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return nil, err
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				return nil, errors.New("picture download: " + resp.Status)
			}
			return resp.Body, nil
		}}
}

func (c *avatarCache) file(jid string, big bool) string {
	h := sha1.Sum([]byte(jid))
	name := hex.EncodeToString(h[:10])
	if big {
		name += "-big"
	}
	return filepath.Join(c.dir, name+".jpg")
}

func fresh(path string, maxAge time.Duration) bool {
	st, err := os.Stat(path)
	return err == nil && time.Since(st.ModTime()) < maxAge
}

// path returns the cached picture of jid, fetching it when missing or stale.
func (c *avatarCache) path(ctx context.Context, jid types.JID, big bool) (string, error) {
	p := c.file(jid.String(), big)
	none := p + ".none"
	if fresh(p, avatarFresh) {
		return p, nil
	}
	if fresh(none, noAvatarFresh) {
		return "", ErrNoAvatar
	}
	c.mu.Lock()
	if wait, busy := c.inflight[p]; busy {
		c.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		if fresh(p, avatarFresh) {
			return p, nil
		}
		return "", ErrNoAvatar
	}
	done := make(chan struct{})
	c.inflight[p] = done
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.inflight, p)
		c.mu.Unlock()
		close(done)
	}()

	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-c.sem }()

	os.MkdirAll(c.dir, 0o755)
	url, err := c.fetch(ctx, jid, big)
	if errors.Is(err, ErrNoAvatar) || (err == nil && url == "") {
		os.WriteFile(none, nil, 0o644)
		os.Remove(p)
		return "", ErrNoAvatar
	}
	if err != nil {
		if _, statErr := os.Stat(p); statErr == nil {
			return p, nil // stale beats nothing when offline
		}
		return "", err
	}
	body, err := c.get(ctx, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	tmp, err := os.CreateTemp(c.dir, "pic-*.part")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(tmp, io.LimitReader(body, 5<<20))
	tmp.Close()
	if err == nil {
		os.Remove(p)
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	os.Remove(none)
	return p, nil
}

// SetProfileDir turns on profile pictures, cached in dir.
func (e *Engine) SetProfileDir(dir string) {
	c := newAvatarCache(dir)
	c.fetch = func(ctx context.Context, jid types.JID, big bool) (string, error) {
		e.mu.Lock()
		cli := e.cli
		e.mu.Unlock()
		if cli == nil {
			return "", errors.New("not connected")
		}
		info, err := cli.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{Preview: !big})
		switch {
		case errors.Is(err, whatsmeow.ErrProfilePictureNotSet), errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized):
			return "", ErrNoAvatar
		case err != nil:
			return "", err
		case info == nil:
			return "", ErrNoAvatar
		}
		return info.URL, nil
	}
	e.avatars = c
}

// Avatar returns the local file of a profile picture (big = full size).
func (e *Engine) Avatar(ctx context.Context, jid string, big bool) (string, error) {
	if e.avatars == nil {
		return "", ErrNoAvatar
	}
	j, err := types.ParseJID(jid)
	if err != nil {
		return "", err
	}
	return e.avatars.path(ctx, j.ToNonAD(), big)
}

// phoneOf returns "+<number>" for a person's JID, through the LID map if needed.
func (e *Engine) phoneOf(j types.JID) string {
	if j.Server == types.DefaultUserServer {
		return "+" + j.User
	}
	if e.altJID != nil {
		if alt, ok := e.altJID(j); ok && alt.Server == types.DefaultUserServer {
			return "+" + alt.User
		}
	}
	return ""
}

// ChatInfo fetches what the info screen shows (network: group info, about).
func (e *Engine) ChatInfo(ctx context.Context, jid string) (model.Info, error) {
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	j, err := types.ParseJID(jid)
	if err != nil {
		return model.Info{}, err
	}
	j = j.ToNonAD()
	in := model.Info{JID: j.String(), IsGroup: j.Server == types.GroupServer}
	if cli == nil {
		return in, errors.New("not connected")
	}
	if in.IsGroup {
		g, err := cli.GetGroupInfo(ctx, j)
		if err != nil {
			return in, err
		}
		in.Name, in.About = g.Name, g.Topic
		if !g.GroupCreated.IsZero() {
			in.Created = g.GroupCreated.Unix()
		}
		me := cli.Store.ID.ToNonAD().User
		myLID := cli.Store.GetLID().User
		for _, p := range g.Participants {
			pj := p.JID.ToNonAD()
			m := model.Member{JID: pj.String(), Admin: p.IsAdmin || p.IsSuperAdmin, Me: pj.User == me || pj.User == myLID}
			if m.Me {
				m.Name = "You"
			} else if m.Name = e.ChatName(pj.String()); m.Name == "" {
				if ph := e.phoneOf(pj); ph != "" {
					m.Name = ph
				} else if !p.PhoneNumber.IsEmpty() {
					m.Name = "+" + p.PhoneNumber.User
				}
			}
			in.Members = append(in.Members, m)
		}
		sort.SliceStable(in.Members, func(a, b int) bool {
			ma, mb := in.Members[a], in.Members[b]
			if ma.Me != mb.Me {
				return ma.Me
			}
			if ma.Admin != mb.Admin {
				return ma.Admin
			}
			return strings.ToLower(ma.Name) < strings.ToLower(mb.Name)
		})
		return in, nil
	}
	in.Name = e.ChatName(j.String())
	in.Phone = e.phoneOf(j)
	if users, err := cli.GetUserInfo(ctx, []types.JID{j}); err == nil {
		for _, u := range users {
			in.About = u.Status
		}
	}
	return in, nil
}
