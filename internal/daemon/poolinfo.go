package daemon

import (
	"context"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/pool"
	"agentbox/internal/poolkey"
)

// What a pool's hub says of the hub pool it places on (api.Pool.Info) is
// asked for when the pools are listed, and kept a little while: a list the
// app polls doesn't ask every hub every time, and a hub that doesn't answer
// soon is listed without it.
const (
	poolInfoFor     = 30 * time.Second
	poolInfoTimeout = 3 * time.Second
)

type poolInfoCache struct {
	mu   sync.Mutex
	byID map[string]poolInfoEntry // by hub, token and hub pool
}

type poolInfoEntry struct {
	info *api.HubPoolInfo
	err  string
	at   time.Time
}

// poolInfo fills in p's hub pool and what its hub says of it.
func (s *Server) poolInfo(ctx context.Context, cfg pool.Config, p *api.Pool) {
	p.HubPool = cfg.HubPool
	key := cfg.Hub + "\x00" + cfg.Token + "\x00" + cfg.HubPool
	c := &s.poolInfos
	c.mu.Lock()
	e, ok := c.byID[key]
	c.mu.Unlock()
	if !ok || time.Since(e.at) > poolInfoFor {
		ctx, cancel := context.WithTimeout(ctx, poolInfoTimeout)
		defer cancel()
		e = poolInfoEntry{at: time.Now()}
		info, err := (&pool.Client{Pool: cfg}).HubPool(ctx)
		if err != nil {
			e.err = err.Error()
		}
		e.info = info
		c.mu.Lock()
		if c.byID == nil {
			c.byID = map[string]poolInfoEntry{}
		}
		c.byID[key] = e
		c.mu.Unlock()
	}
	p.Info, p.InfoError = e.info, e.err
	p.Encryption = poolEncryption(cfg, e.info)
}

// poolEncryption is the pool's encryption, as this machine holds it to: what
// the hub says matters only for a pool connected in the clear, to say that it
// needs a key before an agent waits for a machine there.
func poolEncryption(cfg pool.Config, info *api.HubPoolInfo) *api.PoolEncryption {
	problem := pool.EncryptionProblem(cfg)
	if !cfg.Encrypted() {
		switch {
		case info != nil && info.Encrypted, problem != nil:
			return &api.PoolEncryption{State: api.PoolNeedsKey, Reason: pool.ErrEncryptedOnly.Error()}
		}
		return &api.PoolEncryption{State: api.PoolInTheClear}
	}
	key, err := poolkey.ParseConnectKey(cfg.Key)
	if err != nil {
		return &api.PoolEncryption{State: api.PoolEncryptionFailing, Reason: err.Error()}
	}
	out := &api.PoolEncryption{State: api.PoolEncrypted, Fingerprint: key.Fingerprint()}
	if problem != nil {
		out.State, out.Reason = api.PoolEncryptionFailing, problem.Error()
	}
	return out
}

// forgetPoolInfo drops what was kept of a pool's hub pool, once the pool
// changed.
func (s *Server) forgetPoolInfo() {
	s.poolInfos.mu.Lock()
	s.poolInfos.byID = nil
	s.poolInfos.mu.Unlock()
}
