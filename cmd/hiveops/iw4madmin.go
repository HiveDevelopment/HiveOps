package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/iw4madmin"
	"github.com/HiveSoftware/HiveOps/internal/roster"
)

type serverPairs iw4madmin.Mapping

func (p serverPairs) String() string { return "" }
func (p serverPairs) Set(text string) error {
	left, right, _ := strings.Cut(text, "=")
	id, err := strconv.ParseInt(strings.TrimSpace(left), 10, 64)
	if right = strings.TrimSpace(right); err != nil || right == "" {
		return errors.New("write it as <IW4MAdmin server number>=<HiveOps server ID>")
	}
	if p[id] != "" {
		return errors.New("that IW4MAdmin server is named twice")
	}
	p[id] = right
	return nil
}

type importOptions struct {
	path, provider, dsnFile string
	pairs                   serverPairs
	apply                   bool
}

// importIW4MAdmin prints what an import would do, and does it only with --apply.
func importIW4MAdmin(ctx context.Context, c config.Config, o importOptions, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	store, err := database.OpenExisting(ctx, c)
	if err != nil {
		return err
	}
	defer store.DB.Close()
	servers, err := store.Servers(ctx)
	if err != nil {
		return errors.New("read HiveOps servers failed")
	}
	fmt.Fprintln(out, "Reading the IW4MAdmin copy...")
	var snapshot *iw4madmin.Snapshot
	if o.dsnFile != "" {
		dsn, err := os.ReadFile(o.dsnFile)
		if err != nil {
			return errors.New("read the IW4MAdmin DSN file failed")
		}
		snapshot, err = iw4madmin.ReadServer(ctx, o.provider, strings.TrimSpace(string(dsn)))
		if err != nil {
			return err
		}
	} else if snapshot, err = iw4madmin.ReadFile(ctx, o.path); err != nil {
		return err
	}
	pairs, how, err := snapshot.Match(servers, iw4madmin.Mapping(o.pairs))
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	plan, left := snapshot.Plan(pairs, now)
	report, err := store.ImportIW4MAdmin(ctx, plan, o.apply, now)
	if err != nil {
		// Database errors can quote a record, so the detail is left out.
		return errors.New("the import failed and nothing was changed; check that HiveOps is stopped and try again")
	}
	printImport(out, snapshot, servers, pairs, how, report, left, now, o.apply)
	if o.apply && !c.Shadow && len(report.Standing) > 0 {
		fmt.Fprintln(out, "\nShadow mode is off: HiveOps will act on these penalties when the players join.")
	}
	return nil
}

func printImport(out io.Writer, snapshot *iw4madmin.Snapshot, servers []database.Server, pairs iw4madmin.Mapping, how map[int64]string, r database.ImportReport, left iw4madmin.Leftovers, now int64, applied bool) {
	line := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
	date := func(ms int64) string {
		if ms == 0 {
			return "never"
		}
		return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04")
	}
	clean := func(text string) string { return strings.TrimSpace(roster.PlainText(text)) }
	line("\nSERVERS (newest player visit in this copy: %s UTC)", date(left.Newest))
	unpaired := false
	for _, old := range snapshot.Servers {
		target := "not paired, so its players get no profile from it"
		if id := pairs[old.ID]; id != "" {
			i := slices.IndexFunc(servers, func(s database.Server) bool { return s.ID == id })
			target = clean(servers[i].Name) + " (" + how[old.ID] + ")"
		} else {
			unpaired = true
		}
		line("  %d  %s  %s  ->  %s", old.ID, clean(old.Endpoint), clean(old.Name), target)
	}
	if unpaired {
		line("  To pair a server, give it the same name in HiveOps, or add --iw4madmin-server <number>=<HiveOps server ID>. HiveOps servers:")
		for _, s := range servers {
			line("    %s  %s", s.ID, clean(s.Name))
		}
	}
	if len(r.Standing) > 0 {
		line("\nPENALTIES THAT WILL STAND, on every server")
		for _, p := range r.Standing {
			line("  %-8s %-24s until %-16s by %s: %s", p.Kind, clean(p.Name), date(p.ExpiresAt), clean(p.ActorName), clean(p.Reason))
		}
	}
	if len(r.Ranks) > 0 {
		line("\nIN-GAME RANKS, on every server")
		for _, v := range r.Ranks {
			line("  %-24s %s -> %s", clean(v.Name), database.RankNames[v.From], database.RankNames[v.To])
		}
	}
	line("\nSUMMARY")
	line("  Players: %d, of which %d are new to HiveOps; %d name records to add", r.Players, r.NewPlayers, r.Names)
	total := 0
	for _, kind := range []string{"warn", "kick", "tempban", "ban", "tempmute", "mute", "flag"} {
		if n := r.Penalties[kind]; n > 0 {
			line("  Penalties, %s: %d", kind, n)
			total += n
		}
	}
	line("  Penalties in total: %d new, %d of them standing; %d were imported before", total, len(r.Standing), r.PenaltiesKnown)
	line("  Ranks to set: %d", len(r.Ranks))
	line("  Staff notes: %d new, %d imported before", r.Notes, r.NotesKnown)
	line("  Chat messages: %d new, %d imported before", r.Chat, r.ChatKnown)
	line("  Statistics: %d new player totals with %d kills, %d imported before", r.Stats, r.StatKills, r.StatsKnown)
	say := func(n int, text string) {
		if n > 0 {
			line("  %d %s", n, text)
		}
	}
	say(r.Lifted, "earlier imported penalties have ended in IW4MAdmin since and end here too")
	say(r.KeptLifted, "penalties stand in IW4MAdmin but were lifted in HiveOps; they stay lifted")
	say(len(r.RanksKept), "ranks were set by HiveOps staff and are left alone")
	say(r.AlreadyCovered, "penalties are kept as history only, because HiveOps has an equal one")
	say(r.ChatRead, "chat messages were already read from the game log by HiveOps; not added twice")
	say(r.ChatMoved, "chat messages imported earlier move to the server that is paired now")
	line("\nWORTH KNOWING")
	if snapshot.OutOfStep {
		line("  This copy is slightly out of step, as when it is made while IW4MAdmin runs. Use it for a preview only; for --apply, stop IW4MAdmin and copy the folder again.")
	}
	say(left.NoServer, "players were not seen on a paired server; their penalties, ranks, notes and chat count. Until they join, only owners can open their profile, from a penalty or chat message")
	named := func(ids []string) string {
		list := []string{}
		for _, id := range ids {
			if i := slices.IndexFunc(servers, func(s database.Server) bool { return s.ID == id }); i >= 0 {
				list = append(list, clean(servers[i].Name))
			}
		}
		return strings.Join(list, ", ")
	}
	if r.Stats > 0 {
		line("  HiveOps also counts what a game log already holds when it starts to follow it. Let it start with a new, empty log after the import, or those kills count twice.")
	}
	if len(r.StatsTakenOut) > 0 {
		line("  HiveOps counted on these servers too, so its own counts were taken out of the imported statistics: %s", named(r.StatsTakenOut))
	}
	if len(r.StatsWaiting) > 0 {
		line("  Statistics are LEFT OUT for these servers, because HiveOps has not counted everything it read there. Start HiveOps, wait until the leaderboard opens, stop it and run this again: %s", named(r.StatsWaiting))
	}
	if len(r.StatsLeftOut) > 0 {
		line("  Statistics are LEFT OUT for these servers, because HiveOps counted there after this copy was made and some kills would count twice: %s", named(r.StatsLeftOut))
	}
	say(left.StatsNoServer, "statistics totals are from servers that are not paired; add the server to HiveOps and pair it to import them")
	say(left.ChatNoServer, "chat messages are from servers that are not paired; they belong to the player and name the IW4MAdmin server")
	if r.Chat > 0 {
		line("  Imported chat is for staff only. IW4MAdmin does not mark team chat, so some of it can be team chat.")
	}
	say(left.Covered, "standing penalties are kept as history, because the same player has another that lasts at least as long")
	say(left.LiftTimeUnknown, "ended penalties have no recorded end; the import time is used and the record says so")
	say(left.Shortened, "reasons were longer than 200 characters and are shortened")
	say(left.SharedNames, "older names belong to accounts that share a link, so whose they are is unclear; left out")
	people := func(names []string, text string) {
		if len(names) == 0 {
			return
		}
		line("  %d %s:", len(names), text)
		for _, name := range names {
			line("    %s", clean(name))
		}
	}
	say(left.Linked, "of the bans are for accounts IW4MAdmin blocks because of another account's ban; their reason ends in \"(linked account)\", and each is lifted on its own")
	say(left.LinkedFree, "accounts are linked to a banned player, but IW4MAdmin lets them play; not banned here either")
	people(left.MarkedOnly, "players are marked as banned, but no standing ban covers them, so IW4MAdmin would let them in; not banned here")
	people(left.Creators, "players hold IW4MAdmin's unused Creator level; no rank is given")
	line("\nNOT IMPORTED")
	line("  Website logins and passwords, two-factor codes, IP addresses, total play time")
	say(left.Generated, "bots or players without a real ID")
	say(left.OtherGames, "players of other games")
	say(left.UnknownGame, "players whose game is not recorded")
	say(left.PenaltiesWithoutPlayer, "penalties of those bots and players")
	say(left.Reports, "player reports (IW4MAdmin does not record the server)")
	say(left.Removals, "unban, unmute and unflag entries (used to fill in who ended a penalty)")
	say(left.Unsupported, "penalties of a kind HiveOps does not have")
	say(left.DetectionDetails, "automatic detection details; the penalties themselves are imported")
	line("  Skill, ranking and score per minute, best streaks, and headshots by weapon: HiveOps has no equal for them, or IW4MAdmin does not keep them")
	say(left.StatsSkipped, "statistics totals of a skipped player")
	say(left.StatsEmpty, "statistics totals without a kill or death")
	say(left.ChatCommands, "chat messages that are typed commands or empty")
	say(left.ChatSkipped, "chat messages without a time, or of a skipped player")
	say(left.UnreadableNotes, "notes that cannot be read or belong to a skipped player")
	labels := make([]string, 0, len(left.Others))
	for label := range left.Others {
		labels = append(labels, label)
	}
	slices.Sort(labels)
	for _, label := range labels {
		line("  %d %s", left.Others[label], label)
	}
	if applied {
		if r.Changes() {
			line("\nImported. Player names appear in HiveOps as it works through them after the next start.")
		} else {
			line("\nThere was nothing new to import.")
		}
	} else {
		line("\nPREVIEW ONLY: nothing was changed. Back up HiveOps, stop it, and add --apply to import.")
	}
}
