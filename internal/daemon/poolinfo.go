package daemon

import (
	"context"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/pool"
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
}

// forgetPoolInfo drops what was kept of a pool's hub pool, once the pool
// changed.
func (s *Server) forgetPoolInfo() {
	s.poolInfos.mu.Lock()
	s.poolInfos.byID = nil
	s.poolInfos.mu.Unlock()
}
