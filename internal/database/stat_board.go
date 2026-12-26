package database

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// Ranking everybody takes most of a second with tens of thousands of players,
// and SQLite serves one query at a time. So the totals of everybody are kept in
// memory for each group of servers somebody looks at, and renewed in the
// background. Which servers may be seen is still asked for every request.
type statBoard struct {
	players []statPlayer
	index   map[string]int
	servers map[string]reported

	mu     sync.Mutex
	orders map[string]statOrder
}
type statPlayer struct {
	id, name string
	StatTotals
	wins, losses, draws, lastAt int64
	server                      string // where the name is from
}

// reported says what one server has reported.
type reported struct{ results, shots bool }

// statOrder lists the players by place, and each player's place.
type statOrder struct{ byPlace, place []int32 }

type cacheLoad[T any] struct {
	done  chan struct{}
	value *T
	err   error
}
type cacheEntry[T any] struct {
	value  *T
	loaded time.Time
	load   *cacheLoad[T]
	used   time.Time
}

// memoryCache keeps what takes long to read. Several visitors who want the same wait
// for one read.
type memoryCache[T any] struct {
	ctx     context.Context
	maxAge  time.Duration
	mu      sync.Mutex
	loads   *sync.WaitGroup
	entries map[string]*cacheEntry[T]
	empty   func(*T) bool
}

const (
	maxBoards        = 8
	boardLoadTimeout = 30 * time.Second
	// A board is still shown while a new one is loading, up to this many times
	// its usual age.
	staleBoards = 10
	// Nobody yet is kept only this long, so a new community sees its first player soon.
	emptyMaxAge = time.Second
)

// CacheStats keeps leaderboards and the public player directory for maxAge until ctx
// ends. The caller cancels ctx and calls the returned function before it closes the
// database.
func (s *Store) CacheStats(ctx context.Context, maxAge time.Duration) (wait func()) {
	loads := &sync.WaitGroup{}
	s.boards = &memoryCache[statBoard]{ctx: ctx, maxAge: maxAge, loads: loads, entries: map[string]*cacheEntry[statBoard]{}, empty: func(b *statBoard) bool { return len(b.players) == 0 }}
	s.directory = &memoryCache[[]PublicPlayer]{ctx: ctx, maxAge: maxAge, loads: loads, entries: map[string]*cacheEntry[[]PublicPlayer]{}, empty: func(list *[]PublicPlayer) bool { return len(*list) == 0 }}
	return loads.Wait
}

// cacheKey names a group of servers, sorting them first.
func cacheKey(ids []string, hideBots bool) string {
	slices.Sort(ids)
	key := strings.Join(ids, "\n")
	if hideBots {
		key += "\nwithout bots"
	}
	return key
}

// statServers lists the servers whose statistics a scope may see.
func (s *Store) statServers(ctx context.Context, scope StatScope) ([]StatServer, error) {
	where, args := s.statWhere(scope, "t")
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT t.server_id,t.name FROM (SELECT id AS server_id,name FROM game_servers) t WHERE `+where+` ORDER BY t.name,t.server_id LIMIT 1000`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []StatServer{}
	for rows.Next() {
		var v StatServer
		if err = rows.Scan(&v.ID, &v.Name); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

// board returns everybody's totals on the servers a scope may see.
func (s *Store) board(ctx context.Context, servers []StatServer) (*statBoard, error) {
	ids := make([]string, len(servers))
	for i, v := range servers {
		ids[i] = v.ID
	}
	hideBots := s.BotsHidden()
	return s.boards.get(ctx, cacheKey(ids, hideBots), func(ctx context.Context) (*statBoard, error) { return s.loadBoard(ctx, ids, hideBots) })
}

func (c *memoryCache[T]) get(ctx context.Context, key string, read func(context.Context) (*T, error)) (*T, error) {
	if c == nil {
		return read(ctx)
	}
	c.mu.Lock()
	e := c.entries[key]
	if e == nil {
		if len(c.entries) >= maxBoards {
			oldest := ""
			for k, v := range c.entries {
				if oldest == "" || v.used.Before(c.entries[oldest].used) {
					oldest = k
				}
			}
			delete(c.entries, oldest)
		}
		e = &cacheEntry[T]{}
		c.entries[key] = e
	}
	e.used = time.Now()
	have, loaded, maxAge := e.value, e.loaded, c.maxAge
	if have != nil && c.empty(have) {
		maxAge = min(maxAge, emptyMaxAge)
	}
	if have != nil && time.Since(loaded) < maxAge {
		c.mu.Unlock()
		return have, nil
	}
	load := e.load
	if load == nil {
		if err := c.ctx.Err(); err != nil {
			c.mu.Unlock()
			return nil, err
		}
		load = &cacheLoad[T]{done: make(chan struct{})}
		e.load = load
		c.loads.Add(1)
		// A visitor who leaves must not stop what others are waiting for.
		go func() {
			defer c.loads.Done()
			loadCtx, cancel := context.WithTimeout(c.ctx, boardLoadTimeout)
			defer cancel()
			at := time.Now()
			load.value, load.err = read(loadCtx)
			c.mu.Lock()
			if e.load = nil; load.err == nil {
				e.value, e.loaded = load.value, at
			}
			c.mu.Unlock()
			close(load.done)
		}()
	}
	c.mu.Unlock()
	if have != nil && time.Since(loaded) < staleBoards*maxAge {
		return have, nil
	}
	select {
	case <-load.done:
		return load.value, load.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Store) loadBoard(ctx context.Context, servers []string, hideBots bool) (*statBoard, error) {
	b := &statBoard{index: map[string]int{}, servers: map[string]reported{}, orders: map[string]statOrder{}}
	if len(servers) == 0 {
		return b, nil
	}
	args := make([]any, len(servers))
	for i, id := range servers {
		args[i] = id
	}
	in := ` WHERE t.server_id IN (?` + strings.Repeat(",?", len(servers)-1) + `)`
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT t.player_id,t.server_id,t.guid,t.name,t.kills,t.deaths,t.best_streak,t.wins,t.losses,t.draws,t.matches,t.shots,t.shot_hits,t.last_at FROM `+allStats+` t`+in), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var server, guid string
		var p statPlayer
		if err = rows.Scan(&p.id, &server, &guid, &p.name, &p.Kills, &p.Deaths, &p.BestStreak, &p.wins, &p.losses, &p.draws, &p.Matches, &p.shots, &p.shotHits, &p.lastAt); err != nil {
			return nil, err
		}
		if hideBots && strings.HasPrefix(strings.ToLower(guid), "bot") {
			continue
		}
		told := b.servers[server]
		b.servers[server] = reported{told.results || p.wins+p.losses+p.draws > 0, told.shots || p.shots > 0}
		if p.name == guid {
			p.name = "Unnamed player"
		}
		p.server = server
		i, found := b.index[p.id]
		if !found {
			b.index[p.id] = len(b.players)
			b.players = append(b.players, p)
			continue
		}
		to := &b.players[i]
		if p.lastAt > to.lastAt || p.lastAt == to.lastAt && server < to.server {
			to.name, to.server, to.lastAt = p.name, server, p.lastAt
		}
		to.Kills += p.Kills
		to.Deaths += p.Deaths
		to.BestStreak = max(to.BestStreak, p.BestStreak)
		to.wins += p.wins
		to.losses += p.losses
		to.draws += p.draws
		to.Matches += p.Matches
		to.shots += p.shots
		to.shotHits += p.shotHits
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range b.players {
		p := &b.players[i]
		p.finish(p.wins, p.losses, p.draws)
	}
	return b, nil
}

// sortValue gives the figure to sort by, and a group: players without enough to
// be compared come after the others in either direction.
func (p *statPlayer) sortValue(sort string) (group int, value float64) {
	later := func(yes bool) int {
		if yes {
			return 1
		}
		return 0
	}
	noResults := later(p.wins+p.losses+p.draws == 0)
	switch sort {
	case "deaths":
		return 0, float64(p.Deaths)
	case "kd":
		return later(p.Kills < LeaderboardMinKills), p.KD
	case "streak":
		return 0, float64(p.BestStreak)
	case "wins":
		return noResults, float64(p.wins)
	case "losses":
		return noResults, float64(p.losses)
	case "accuracy":
		if p.shots <= 0 {
			return 2, 0
		}
		return later(p.shots < LeaderboardMinShots), float64(p.shotHits) / float64(p.shots)
	}
	return 0, float64(p.Kills)
}

// order ranks everybody once and remembers it.
func (b *statBoard) order(sort string, ascending bool) statOrder {
	key := sort
	if ascending {
		key += " up"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if o, found := b.orders[key]; found {
		return o
	}
	type ranked struct {
		group int
		value float64
	}
	values := make([]ranked, len(b.players))
	o := statOrder{make([]int32, len(b.players)), make([]int32, len(b.players))}
	for i := range b.players {
		o.byPlace[i] = int32(i)
		values[i].group, values[i].value = b.players[i].sortValue(sort)
		if !ascending {
			values[i].value = -values[i].value
		}
	}
	slices.SortFunc(o.byPlace, func(x, y int32) int {
		v, w, p, q := &values[x], &values[y], &b.players[x], &b.players[y]
		return cmp.Or(cmp.Compare(v.group, w.group), cmp.Compare(v.value, w.value), cmp.Compare(q.Kills, p.Kills), cmp.Compare(p.Deaths, q.Deaths), cmp.Compare(p.id, q.id))
	})
	for place, i := range o.byPlace {
		o.place[i] = int32(place + 1)
	}
	b.orders[key] = o
	return o
}
