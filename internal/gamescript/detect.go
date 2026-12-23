package gamescript

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The checks, their limits and their order are those of the inspected IW4MAdmin
// Stats plugin (MIT licence, Copyright (c) RaidMax), including the weapons it
// leaves out on IW4. HiveOps judges one connection at a time and never mixes in
// averages from earlier ones, so its lifetime variants are not here.
const (
	CheckOffset = "offset"
	CheckSnap   = "snap"
	CheckStrain = "strain"
	CheckRecoil = "recoil"
	CheckButton = "button"
	CheckBone   = "bone"
	CheckChest  = "chest"

	VerdictFlag = "flag"
	VerdictBan  = "ban"

	lowSample, mediumSample, highSample = 15, 30, 100
)

var Checks = []string{CheckOffset, CheckSnap, CheckStrain, CheckRecoil, CheckButton, CheckBone, CheckChest}

var (
	noChest  = regexp.MustCompile(`m21.+`)
	noRecoil = regexp.MustCompile(`ranger.*_mp|model1887.*_mp|.+shotgun.*_mp|turret_minigun_mp`)
	noButton = regexp.MustCompile(`akimbo`)
)

type angles [3]float64

type hit struct {
	kill             bool
	attacker, victim string
	weapon, location string
	at               int64 // game time in milliseconds
	pressed          int64 // game time of the last attack press on this map, or 0
	distance         float64
	view             angles
	around           [5]angles
}

var errHit = errors.New("not a hit line")

var (
	guidText = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	nameText = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
)

func parseAngles(text string) (v angles, err error) {
	parts := strings.Split(text, ",")
	if len(parts) != 3 {
		return v, errHit
	}
	for i, part := range parts {
		n, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || math.IsNaN(n) || math.Abs(n) > 720 {
			return v, errHit
		}
		v[i] = n
	}
	return v, nil
}

// parseHit reads "H;1;D|K;attacker;victim;weapon;location;means;time;distance;
// press;view;five angle samples". Anything unexpected is refused whole.
func parseHit(text string) (h hit, err error) {
	p := strings.Split(text, ";")
	if len(p) != 17 || p[0] != "H" || p[1] != "1" || p[2] != "D" && p[2] != "K" {
		return h, errHit
	}
	h.kill, h.attacker, h.victim, h.weapon, h.location = p[2] == "K", p[3], p[4], strings.ToLower(p[5]), p[6]
	if !guidText.MatchString(h.attacker) || !guidText.MatchString(h.victim) || !nameText.MatchString(h.weapon) || !nameText.MatchString(h.location) || h.location == "none" || h.location == "shield" {
		return h, errHit
	}
	if p[7] != "MOD_PISTOL_BULLET" && p[7] != "MOD_RIFLE_BULLET" && p[7] != "MOD_HEAD_SHOT" {
		return h, errHit
	}
	numbers := [3]int64{}
	for i := range numbers {
		if numbers[i], err = strconv.ParseInt(p[8+i], 10, 64); err != nil || numbers[i] < 0 || numbers[i] > 1<<31 {
			return h, errHit
		}
	}
	h.at, h.distance, h.pressed = numbers[0], float64(numbers[1]), numbers[2]
	if h.view, err = parseAngles(p[11]); err != nil {
		return h, err
	}
	for i := range h.around {
		if h.around[i], err = parseAngles(p[12+i]); err != nil {
			return h, err
		}
	}
	return h, nil
}

type finding struct {
	Check, Verdict string
	Value          float64
	Hits           int
	Location       string
}

type tally struct {
	count  int
	offset float64
}

// detector holds one player's hits during one connection.
type detector struct {
	locations   map[string]*tally
	hits, kills int
	weapon      string
	last        int64

	snaps       int
	snap        float64
	snapVictim  string
	snapAt      int64
	snapStarted bool

	strain      float64
	strainAngle *angles

	recoils int
	recoil  float64
}

func newDetector() *detector { return &detector{locations: map[string]*tally{}} }

// newMap forgets what depends on the game clock, which starts again on each map.
func (d *detector) newMap() {
	d.last, d.snapAt, d.snapStarted, d.snapVictim = 0, 0, false, ""
	d.recoils, d.recoil = 0, 0
	d.strain, d.strainAngle = 0, nil
}

func (d *detector) add(h hit) []finding {
	delta := h.at - d.last
	if delta < 0 || d.weapon != h.weapon && delta == 50 {
		return nil
	}
	results := []finding{}
	found := func(check, verdict string, value float64, hits int, location string) {
		results = append(results, finding{check, verdict, value, hits, location})
	}
	d.weapon = h.weapon
	place := d.locations[h.location]
	if place == nil {
		place = &tally{}
		d.locations[h.location] = place
	}
	place.count++
	d.hits++
	if h.kill {
		d.kills++
	}

	// Snap: a sharp change of aim just before the hit.
	still := h.around[0] == h.around[1] && h.around[3] == h.around[4]
	if !still && (!d.snapStarted || d.snapVictim != h.victim || h.at-d.snapAt >= 1000) {
		d.snaps++
		d.snap += (snapDistance(h.around[0], h.around[1], h.view) - d.snap) / float64(d.snaps)
		if d.snaps >= mediumSample && d.snap >= 7.6 {
			found(CheckSnap, VerdictFlag, d.snap, d.snaps, "")
		}
		if d.snaps >= mediumSample && d.snap >= 11.7 {
			found(CheckSnap, VerdictBan, d.snap, d.snaps, "")
		}
		d.snapStarted, d.snapVictim, d.snapAt = true, h.victim, h.at
	} else if !d.snapStarted {
		d.snapStarted, d.snapVictim, d.snapAt = true, h.victim, h.at
	}

	// Offset: the view at the hit is not between the views around it.
	place.offset += (viewOffset(h.around[1], h.around[3], h.view) - place.offset) / float64(place.count)
	offset := 0.0
	for _, v := range d.locations {
		offset += v.offset * float64(v.count)
	}
	offset /= float64(d.hits)
	if d.hits >= 2*mediumSample && offset > maxOffset(d.hits) {
		found(CheckOffset, VerdictBan, offset, d.hits, h.location)
	}

	// Strain: large, fast and distant aim changes one after another.
	since := int64(50)
	if d.last != 0 {
		since = max(50, delta)
	}
	d.last = h.at
	if strain := d.addStrain(h.distance, h.view, float64(since)); strain > 0.9 && d.hits >= 5 {
		found(CheckStrain, VerdictBan, strain, d.hits, "")
	} else if strain > 0.36 {
		found(CheckStrain, VerdictFlag, strain, d.hits, "")
	}

	// Recoil: the view never rolls on a whole map.
	if !noRecoil.MatchString(h.weapon) {
		roll := h.view[2]
		for _, v := range h.around {
			roll += v[2]
		}
		d.recoils++
		d.recoil += (roll/6 - d.recoil) / float64(d.recoils)
		if d.recoils >= lowSample && d.kills > 5 && d.recoil == 0 {
			found(CheckRecoil, VerdictBan, 0, d.hits, "")
		}
	}

	// Button: hits without the attack button ever being pressed on this map.
	if h.pressed <= 0 && !noButton.MatchString(h.weapon) {
		found(CheckButton, VerdictBan, 0, d.hits, "")
	}

	// Bone: too large a share of hits in the head, or in any one place.
	if d.kills >= lowSample {
		margin, weight := 1.6455/math.Sqrt(float64(d.hits)), min(1, float64(d.hits-lowSample)/float64(60-lowSample))
		head, most, where := 0, 0, ""
		for name, v := range d.locations {
			if name == "head" || name == "helmet" || name == "neck" {
				head += v.count
			}
			if v.count > most || v.count == most && name < where {
				most, where = v.count, name
			}
		}
		headshots, bone := float64(head)/float64(d.hits), float64(most)/float64(d.hits)
		if verdict := judge(headshots, limit(0.222, 0.1769994181, 0.03924263235, 2, weight)+margin, limit(0.222, 0.1769994181, 0.03924263235, 3.5, weight)+margin); verdict != "" {
			found(CheckBone, verdict, headshots, d.hits, "head")
		} else if verdict := judge(bone, limit(0.4593110238, 0.1324612879, 0.0515753935, 2.25, weight)+margin, limit(0.4593110238, 0.1324612879, 0.0515753935, 3.25, weight)+margin); verdict != "" {
			found(CheckBone, verdict, bone, d.hits, where)
		}
	}

	// Chest: far more upper than lower body hits.
	if upper := d.locations["torso_upper"]; upper != nil && upper.count >= mediumSample && !noChest.MatchString(h.weapon) {
		// Without any lower body hit the ratio has no value, so one is assumed.
		lower := 1
		if v := d.locations["torso_lower"]; v != nil {
			lower = v.count
		}
		ratio, margin, weight := float64(upper.count)/float64(lower), 1.6455/math.Sqrt(float64(upper.count)), min(1, float64(upper.count-mediumSample)/float64(highSample-lowSample))
		verdict := judge(ratio, limit(0.4435, 0.2859234644, 0.2195212861, 3, weight)+margin, limit(0.4435, 0.2859234644, 0.2195212861, 4, weight)+margin)
		if verdict == VerdictBan && upper.count < 2*mediumSample {
			verdict = VerdictFlag
		}
		if verdict != "" {
			found(CheckChest, verdict, ratio, upper.count, "torso_upper")
		}
	}
	return results
}

func judge(value, flag, ban float64) string {
	switch {
	case value > flag && value > ban:
		return VerdictBan
	case value > flag:
		return VerdictFlag
	}
	return ""
}

// limit moves from the small-sample deviation to the large-sample one.
func limit(mean, low, high, deviations, weight float64) float64 {
	return mean + deviations*(low+(high-low)*weight)
}

func maxOffset(hits int) float64 {
	const mean, deviation = -2.3243889, 0.5851351
	part := mean / math.Sqrt(float64(hits))
	return math.Exp(max(mean+part, mean-part) + 4*deviation)
}

func apart(a, b float64) float64 { return 180 - math.Abs(math.Mod(math.Abs(a-b), 360)-180) }

// turn is the signed way from a to b, at most half a circle.
func turn(a, b float64) float64 {
	d := math.Mod(b-a, 360)
	if d < -180 {
		d += 360
	} else if d > 180 {
		d -= 360
	}
	return d
}

func snapDistance(a, b, c angles) float64 {
	x := math.Abs(turn(b[0], c[0]) - turn(a[0], b[0]))
	y := math.Abs(turn(b[1], c[1]) - turn(a[1], b[1]))
	return math.Hypot(x, y)
}

// viewOffset is 0 when c lies on the way from a to b, and otherwise the detour.
func viewOffset(a, b, c angles) float64 {
	x := (apart(a[0], b[0]) - apart(a[0], c[0]) - apart(b[0], c[0])) / 2
	y := (apart(a[1], b[1]) - apart(a[1], c[1]) - apart(b[1], c[1])) / 2
	return math.Round(math.Hypot(x, y)*10000) / 10000
}

func (d *detector) addStrain(distance float64, view angles, ms float64) float64 {
	if d.strainAngle == nil {
		d.strainAngle = &view
	}
	d.strain *= math.Pow(0.9, math.Pow(2, ms/250)/1000)
	moved := apart(view[0], d.strainAngle[0]) + apart(view[1], d.strainAngle[1])
	if moved == 0 {
		return d.strain
	}
	d.strain += math.Pow(moved, 0.99) / ms * distance / 1000
	d.strainAngle = &view
	return d.strain
}
