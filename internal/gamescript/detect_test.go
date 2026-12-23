package gamescript

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

type shot struct {
	kill             bool
	attacker, weapon string
	location         string
	at, distance     int
	pressed          int
	view             string
	around           [5]string
}

func (s shot) text() string {
	kind := "D"
	if s.kill {
		kind = "K"
	}
	return fmt.Sprintf("H;1;%s;%s;victim1;%s;%s;MOD_RIFLE_BULLET;%d;%d;%d;%s;%s", kind, s.attacker, s.weapon, s.location, s.at, s.distance, s.pressed, s.view, strings.Join(s.around[:], ";"))
}

// honest is a steady hit by a player whose aim moves smoothly.
func honest(n int) shot {
	at := func(step float64) string { return fmt.Sprintf("%.3f,%.3f,0.1", 2+step*0.1, 40+step*0.1) }
	places := []string{"torso_upper", "torso_lower", "head", "left_arm_upper", "right_leg_upper", "torso_lower", "neck", "left_leg_lower"}
	return shot{attacker: "abc12345", weapon: "ak47_mp", location: places[n%len(places)], at: 10000 + n*2000, distance: 600, pressed: 9000, kill: n%2 == 0, view: at(0), around: [5]string{at(-2), at(-1), at(0), at(1), at(2)}}
}

func run(t *testing.T, hits int, change func(int, *shot)) map[string]finding {
	t.Helper()
	d, all := newDetector(), map[string]finding{}
	for n := range hits {
		s := honest(n)
		change(n, &s)
		h, err := parseHit(s.text())
		if err != nil {
			t.Fatal(err, s.text())
		}
		for _, v := range d.add(h) {
			all[v.Check+" "+v.Verdict] = v
		}
	}
	return all
}

func TestChecks(t *testing.T) {
	if got := run(t, 200, func(int, *shot) {}); len(got) != 0 {
		t.Fatal("an ordinary player was reported", got)
	}
	for name, v := range map[string]struct {
		want   string
		change func(int, *shot)
	}{
		"head only":   {"bone ban", func(_ int, s *shot) { s.location = "head"; s.kill = true }},
		"one place":   {"bone ban", func(_ int, s *shot) { s.location = "left_foot"; s.kill = true }},
		"chest only":  {"chest ban", func(_ int, s *shot) { s.location = "torso_upper" }},
		"no button":   {"button ban", func(_ int, s *shot) { s.pressed = 0 }},
		"no roll":     {"recoil ban", func(_ int, s *shot) { s.level() }},
		"wrong view":  {"offset ban", func(_ int, s *shot) { s.view = "2,75,0.1" }},
		"snapping":    {"snap ban", func(_ int, s *shot) { s.around[0], s.around[1] = "2,10,0.1", "2,10.5,0.1" }},
		"fast angles": {"strain ban", func(n int, s *shot) { s.view, s.distance, s.at = fmt.Sprintf("2,%d,0.1", n%2*170), 3000, 10000+n*100 }},
	} {
		if got := run(t, 80, v.change); got[v.want].Check == "" {
			t.Errorf("%s: wanted %s, got %v", name, v.want, got)
		}
	}
	// Weapons whose nature would mislead a check are left out of it.
	if got := run(t, 80, func(_ int, s *shot) { s.weapon = "ranger_akimbo_mp"; s.pressed = 0; s.level() }); got["recoil ban"].Check != "" || got["button ban"].Check != "" {
		t.Fatal(got)
	}
	// A few hits prove nothing, whatever they look like.
	if got := run(t, 10, func(_ int, s *shot) { s.location = "head"; s.kill = true; s.level(); s.view = "2,75,0.1" }); got["bone ban"].Check != "" || got["recoil ban"].Check != "" || got["offset ban"].Check != "" {
		t.Fatal(got)
	}
}

func (s *shot) level() {
	s.view = strings.TrimSuffix(s.view, "0.1") + "0"
	for i := range s.around {
		s.around[i] = strings.TrimSuffix(s.around[i], "0.1") + "0"
	}
}

func TestNewMapForgetsTheGameClock(t *testing.T) {
	d := newDetector()
	late, _ := parseHit(func() string { s := honest(500); return s.text() }())
	early, _ := parseHit(func() string { s := honest(0); return s.text() }())
	d.add(late)
	d.add(early)
	if d.hits != 1 {
		t.Fatal("a hit from the past counted")
	}
	d.newMap()
	d.add(early)
	if d.hits != 2 {
		t.Fatal("the next map did not count")
	}
}

func TestHitLinesAreCheckedWhole(t *testing.T) {
	good := honest(1).text()
	if h, err := parseHit(good); err != nil || h.attacker != "abc12345" || h.distance != 600 || h.pressed != 9000 {
		t.Fatal(h, err)
	}
	for _, change := range [][2]string{{"H;1;", "H;2;"}, {"abc12345", "a b"}, {"ak47_mp", ""}, {"MOD_RIFLE_BULLET", "MOD_MELEE"}, {";600;", ";-1;"}, {";600;", ";x;"}, {";9000;", ";99999999999;"}, {"2.000,40.000", "NaN,40"}, {"2.000,40.000", "9999,40"}, {"torso_lower", "none"}, {";1;D", ";1;X"}} {
		text := strings.Replace(good, change[0], change[1], 1)
		if text == good {
			t.Fatal("nothing changed", change)
		}
		if _, err := parseHit(text); err == nil {
			t.Error("accepted", text)
		}
	}
	for range 2000 {
		b := []byte(good)
		b[rand.IntN(len(b))] = byte(rand.IntN(256))
		if h, err := parseHit(string(b[:rand.IntN(len(b)+1)])); err == nil {
			newDetector().add(h)
		}
	}
}

func TestRadarText(t *testing.T) {
	parts, name, clock, players, ok := parseRadar("2|mp_rust|45000/4,abc12345,allies,-10,900,-90,1,3,1,300,ak47_mp/5,bot0,odd,0,0,0,0,0,0,0,none")
	if !ok || parts != 2 || name != "mp_rust" || clock != "45000" || len(players) != 2 || players[0].X != -10 || !players[0].Alive || players[0].Weapon != "ak47_mp" || players[1].Team != "none" || players[1].Weapon != "" || players[1].Alive {
		t.Fatal(parts, name, clock, players, ok)
	}
	if _, _, _, players, ok = parseRadar("1|mp_rust|45000"); !ok || players == nil {
		t.Fatal("an empty server is fine")
	}
	for _, text := range []string{"", "x", "0|mp_rust|1", "1|../x|1", "1|mp_rust|x", "1|mp_rust|1/", "1|mp_rust|1/4,abc", "1|mp_rust|1/99,abc12345,allies,1,1,1,1,1,1,1,none", "1|mp_rust|1/4,abc12345,allies,1e3,1,1,1,1,1,1,none", "1|mp_rust|1/4,a b,allies,1,1,1,1,1,1,1,none"} {
		if _, _, _, _, ok = parseRadar(text); ok {
			t.Error("accepted", text)
		}
	}
	if len(areas) != 27 || areas["mp_rust"] == nil {
		t.Fatal(len(areas))
	}
	for name, a := range areas {
		if a.West <= a.East || a.North <= a.South || a.Right <= a.Left || a.Bottom <= a.Top {
			t.Error(name, *a)
		}
	}
}
