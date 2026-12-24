package state

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/klauspost/compress/dict"
	"github.com/klauspost/compress/zstd"

	"agentbox/internal/api"
)

// TestShrinkGenerated measures, on a generated database (shapedb_test.go),
// what was weighed when past agents' tool output came to be compressed, then
// what compressing and reclaiming do to it. It checks nothing but that no chat
// changes, and takes a while, so it only runs when asked:
//
//	AGENTBOX_SHAPE_AGENTS=100 go test ./internal/state -run TestShrinkGenerated -v
//
// 100 agents make 110 MB in 10 seconds; 1150, 1.2 GB.
func TestShrinkGenerated(t *testing.T) {
	n := 0
	if _, _ = fmt.Sscan(os.Getenv("AGENTBOX_SHAPE_AGENTS"), &n); n == 0 {
		t.Skip("AGENTBOX_SHAPE_AGENTS isn't set")
	}
	ctx := context.Background()
	// Not the test's own directory, which can be memory.
	dir, err := os.MkdirTemp(os.Getenv("HOME"), "agentbox-shape-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	s, err := Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	s.SetLog(t.Logf)
	loadCorpus(t).generate(t, s, shape{archived: n - n/4, live: n / 4, items: 400}, 7)

	var biggest string
	if err := s.db.QueryRow(`SELECT agent FROM chat_items WHERE agent NOT LIKE 'live-%' GROUP BY agent ORDER BY sum(length(data)) DESC LIMIT 1`).Scan(&biggest); err != nil {
		t.Fatal(err)
	}
	want, err := s.ChatItems(ctx, "shop", biggest)
	if err != nil {
		t.Fatal(err)
	}
	measure := func(when string) {
		sp, err := s.Space(ctx)
		if err != nil {
			t.Fatal(err)
		}
		best := time.Hour
		for range 5 {
			start := time.Now()
			if _, err := s.ChatItems(ctx, "shop", biggest); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(start))
		}
		t.Logf("%-10s %5d MB, %4d MB of it free; the biggest past chat, %d items, reads in %s", when, sp.Bytes>>20, sp.Free>>20, len(want), best)
	}
	measure("generated")
	compareWays(t, s)

	chats, err := s.ChatsToPack(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var total PackResult
	var longest time.Duration
	start := time.Now()
	for _, c := range chats {
		res, err := s.PackChat(ctx, c, func(took time.Duration) error { longest = max(longest, took); return nil })
		if err != nil {
			t.Fatal(err)
		}
		total.Items += res.Items
		total.Before += res.Before
		total.After += res.After
	}
	t.Logf("compressed %d items of %d chats, %d MB to %d MB, in %s; the longest step took %s", total.Items, len(chats), total.Before>>20, total.After>>20, time.Since(start), longest)
	measure("compressed")
	whole(t, s, biggest, want)
	start = time.Now()
	if _, _, err := s.Reclaim(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("reclaimed in %s", time.Since(start))
	measure("reclaimed")
	whole(t, s, biggest, want)
}

// compareWays logs what each way of making past agents' tool calls smaller
// saves, and what it costs.
func compareWays(t *testing.T, s *Store) {
	rows, err := s.db.Query(`SELECT agent, id, data FROM chat_items WHERE agent NOT LIKE 'live-%' ORDER BY agent, position`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var chats [][][]byte
	var samples [][]byte
	var raw, stubs, trimmed, deleted int
	last, n := "", 0
	size := func(it api.ChatItem) int { b, _ := json.Marshal(it); return len(b) }
	for rows.Next() {
		var agent, id string
		var data []byte
		if err := rows.Scan(&agent, &id, &data); err != nil {
			t.Fatal(err)
		}
		if agent != last {
			chats, last = append(chats, nil), agent
		}
		stub, ok := packStub(id, data)
		if !ok {
			continue
		}
		chats[len(chats)-1] = append(chats[len(chats)-1], data)
		raw, stubs = raw+len(data), stubs+len(stub)
		if n++; n%97 == 0 && len(samples) < 4000 {
			samples = append(samples, data)
		}
		var it api.ChatItem
		if json.Unmarshal(data, &it) == nil && it.Tool != nil {
			it.Tool.Diffs = nil
			it.Tool.Output = it.Tool.Output[:min(len(it.Tool.Output), 1000)]
			trimmed += len(data) - size(it)
			it.Tool.Output = ""
			deleted += len(data) - size(it)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d items to compress, %d MB; their stubs take %d MB", n, raw>>20, stubs>>20)
	t.Logf("  %-38s saves %4d MB, for good", "cutting output at 1000 and diffs", trimmed>>20)
	t.Logf("  %-38s saves %4d MB, for good", "deleting output and diffs", deleted>>20)
	d, err := dict.BuildZstdDict(samples, dict.Options{MaxDictSize: 112 << 10, HashBytes: 6, ZstdDictID: 7, ZstdLevel: zstd.SpeedBetterCompression})
	if err != nil {
		t.Logf("no dictionary: %v", err)
	}
	for _, way := range []struct {
		name string
		size int
		dict []byte
	}{
		{"one by one", 1, nil}, {"one by one, with a shared dictionary", 1, d},
		{"in packs of 64 KB", 64 << 10, nil}, {"in packs of 256 KB", 256 << 10, nil}, {"in packs of 1 MB", 1 << 20, nil},
	} {
		opts := []zstd.EOption{zstd.WithEncoderLevel(zstd.SpeedBetterCompression), zstd.WithEncoderConcurrency(1)}
		if way.dict != nil {
			opts = append(opts, zstd.WithEncoderDict(way.dict))
		}
		enc, err := zstd.NewWriter(nil, opts...)
		if err != nil {
			t.Fatal(err)
		}
		out, start := 0, time.Now()
		for _, chat := range chats {
			var buf []byte
			for i, data := range chat {
				if buf = append(buf, data...); len(buf) >= way.size || i == len(chat)-1 {
					out += len(enc.EncodeAll(buf, nil))
					buf = buf[:0]
				}
			}
		}
		t.Logf("  %-38s saves %4d MB, to %d MB (%.1fx) in %s", way.name, (raw-stubs-out)>>20, out>>20, float64(raw)/float64(out), time.Since(start).Round(time.Millisecond))
	}
}
