package schedule

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"myacademia/internal/index"
	"myacademia/internal/store"
	"myacademia/internal/vault"
)

type fixture struct {
	t   *testing.T
	v   *vault.Vault
	idx *index.Index
	s   *Store
	db  *store.DataDir
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	data, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { data.Close() })
	v, err := vault.Open(vault.Options{Dir: data.Vault, MaxFileSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	idx := index.New(data.DB, v, log)
	s := NewStore(data.DB, v, idx, log)
	v.Observe(idx.Apply)
	v.Observe(s.Apply)
	return &fixture{t: t, v: v, idx: idx, s: s, db: data}
}

func (f *fixture) write(p, text string) {
	f.t.Helper()
	base := ""
	if file, err := f.v.Read(p); err == nil {
		base = file.Hash
		file.Close()
	}
	if _, err := f.v.Write(context.Background(), "web", p, strings.NewReader(text), base); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) feed(target string) Feed {
	f.t.Helper()
	feed, err := f.s.Changes(context.Background(), target)
	if err != nil {
		f.t.Fatal(err)
	}
	return feed
}

func (f *fixture) ack(target string, cursor int64, events map[string]string) Target {
	f.t.Helper()
	t, err := f.s.Ack(context.Background(), target, cursor, events)
	if err != nil {
		f.t.Fatal(err)
	}
	return t
}

func changesOf(feed Feed) map[string]string {
	out := map[string]string{}
	for _, e := range feed.Changes {
		out[e.Item.Title] = e.Change
	}
	return out
}

const feedSchedule = "## CS1 - A\n- [ ] Quiz {due}`2026-01-02`\n- [ ] Midterm {due}`2026-02-01`\n- [ ] Final {due}`2026-04-01`\n"

func TestQuery(t *testing.T) {
	f := newFixture(t)
	f.write(samplePath, sample(t))
	f.write("Notes/Schedule notes.md", "- [ ] not a schedule {due}`2026-10-01`\n")
	ctx := context.Background()

	all, err := f.s.Query(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Schedules) != 1 || all.Schedules[0].Path != samplePath || len(all.Schedules[0].Courses) != 3 || len(all.Items) != 15 {
		t.Fatalf("all: %d schedules, %d items", len(all.Schedules), len(all.Items))
	}
	if all.Items[0].Title != "A1 Perceptron" || all.Items[len(all.Items)-1].Title != "Final exam" {
		t.Errorf("not soonest first: %s .. %s", all.Items[0].Title, all.Items[len(all.Items)-1].Title)
	}
	open, _ := f.s.Query(ctx, Filter{Status: "open", Course: "cs451", From: "2026-11-01", To: "2026-11-30"})
	var titles []string
	for _, it := range open.Items {
		titles = append(titles, it.Title)
	}
	if strings.Join(titles, ",") != "A4 Graph Algorithms,Midterm,A5 Spark Analytics" {
		t.Errorf("filtered: %v", titles)
	}
	var ie *InputError
	for _, bad := range []Filter{{From: "Nov"}, {To: "2026-02-30"}, {Status: "late"}} {
		if _, err := f.s.Query(ctx, bad); !errors.As(err, &ie) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	mid := find(t, all.Items, "Midterm")
	got, err := f.s.Item(ctx, mid.ID)
	if err != nil || got != mid {
		t.Errorf("item: %+v %v", got, err)
	}
	if _, err := f.s.Item(ctx, "0000000000000000"); !errors.Is(err, ErrNoItem) {
		t.Errorf("missing item: %v", err)
	}
	if files, _ := f.s.FileWith(ctx, "STAT341"); len(files) != 1 {
		t.Errorf("file with STAT341: %v", files)
	}
}

func TestChangeFeed(t *testing.T) {
	f := newFixture(t)
	f.write("T/Schedule.md", feedSchedule)

	// A new target gets everything.
	first := f.feed("google-calendar")
	if !first.FirstSync || len(first.Changes) != 3 || first.Changes[0].Item.Title != "Quiz" {
		t.Fatalf("first feed: %+v", first)
	}
	events := map[string]string{}
	for _, e := range first.Changes {
		events[e.Item.ID] = "ev-" + e.Item.Title
	}
	if tg := f.ack("google-calendar", first.Cursor, events); tg.Pending != 0 {
		t.Fatalf("pending after first sync: %+v", tg)
	}
	if feed := f.feed("google-calendar"); feed.FirstSync || len(feed.Changes) != 0 || feed.SyncedAt == nil {
		t.Fatalf("nothing changed: %+v", feed)
	}

	// Move a date, tick one off, remove one, add two and take one away again.
	f.write("T/Schedule.md", "# T\n## CS1 - A\n- [x] Quiz {due}`2026-01-02` {done}`2026-01-01`\n- [ ] Midterm {due}`2026-02-03`\n- [ ] Lab {due}`2026-03-01`\n- [ ] Typo {due}`2026-03-02`\n")
	f.write("T/Schedule.md", "# T\n## CS1 - A\n- [x] Quiz {due}`2026-01-02` {done}`2026-01-01`\n- [ ] Midterm {due}`2026-02-03`\n- [ ] Lab {due}`2026-03-01`\n")
	feed := f.feed("google-calendar")
	want := map[string]string{"Quiz": "changed", "Midterm": "changed", "Lab": "added", "Final": "removed"}
	if got := changesOf(feed); len(got) != len(want) || got["Quiz"] != "changed" || got["Midterm"] != "changed" || got["Lab"] != "added" || got["Final"] != "removed" {
		t.Fatalf("changes: %v", got)
	}
	for _, e := range feed.Changes {
		if e.Item.Title == "Midterm" && (e.EventID != "ev-Midterm" || e.Item.Due != "2026-02-03") {
			t.Errorf("midterm: %+v", e)
		}
		if e.Item.Title == "Final" && e.EventID != "ev-Final" {
			t.Errorf("removed item lost its event: %+v", e)
		}
	}
	// Another target has not synced at all, so it sees the schedule as it is.
	if other := f.feed("ical"); !other.FirstSync || len(other.Changes) != 3 {
		t.Errorf("other target: %+v", other)
	}
	if ts, _ := f.s.Targets(context.Background()); len(ts) != 1 || ts[0].Pending != 4 {
		t.Errorf("targets: %+v", ts)
	}

	// A change made after the feed was read stays pending after the ack.
	f.write("T/Schedule.md", "# T\n## CS1 - A\n- [x] Quiz {due}`2026-01-02` {done}`2026-01-01`\n- [ ] Midterm {due}`2026-02-04`\n- [ ] Lab {due}`2026-03-01`\n")
	var final, lab string
	for _, e := range feed.Changes {
		switch e.Item.Title {
		case "Final":
			final = e.Item.ID
		case "Lab":
			lab = e.Item.ID
		}
	}
	tg := f.ack("google-calendar", feed.Cursor, map[string]string{final: "", lab: "ev-Lab"})
	if tg.Pending != 1 {
		t.Fatalf("pending: %+v", tg)
	}
	late := f.feed("google-calendar")
	if got := changesOf(late); len(got) != 1 || got["Midterm"] != "changed" || late.Changes[0].Item.Due != "2026-02-04" {
		t.Fatalf("late change: %+v", late)
	}
	events2, _ := f.s.events(context.Background(), "google-calendar")
	if events2[final] != "" || events2[lab] != "ev-Lab" || len(events2) != 3 {
		t.Errorf("events: %v", events2)
	}

	// The journal is pruned to what some target has not seen.
	var n int
	f.db.DB.QueryRow(`SELECT COUNT(*) FROM schedule_changes`).Scan(&n)
	if n != 1 {
		t.Errorf("%d journal rows left", n)
	}
}

// A new title is a change to the item, not another item.
func TestRetitledItemKeepsItsEvent(t *testing.T) {
	f := newFixture(t)
	const cal = "google-calendar"
	sched := func(lines ...string) {
		f.write("T/Schedule.md", ":::{schedule:course code=CS1} A\n"+strings.Join(lines, "\n")+"\n:::\n")
	}
	entries := func(feed Feed) string {
		var out []string
		for _, e := range feed.Changes {
			out = append(out, e.Change+" "+e.Item.Title+" "+e.Item.Due+" "+e.EventID)
		}
		return strings.Join(out, ", ")
	}
	check := func(want string) Feed {
		t.Helper()
		feed := f.feed(cal)
		if got := entries(feed); got != want {
			t.Fatalf("got  %q\nwant %q", got, want)
		}
		return feed
	}
	sched("- [ ] A1 {due}`2026-01-02`", "- [ ] A2 {due}`2026-02-02`")
	first := f.feed(cal)
	events := map[string]string{}
	for _, e := range first.Changes {
		events[e.Item.ID] = "ev-" + e.Item.Title
	}

	// Retitled after the feed was read and before it was acknowledged.
	sched("- [ ] Essay {due}`2026-01-02`", "- [ ] A2 {due}`2026-02-02`")
	f.ack(cal, first.Cursor, events)
	check("changed Essay 2026-01-02 ev-A1")

	// Twice, with a new date, and an item under the old title.
	sched("- [ ] Long essay {due}`2026-01-05`", "- [ ] A2 {due}`2026-02-02`", "- [ ] A1 {due}`2026-03-02`")
	feed := check("changed Long essay 2026-01-05 ev-A1, added A1 2026-03-02 ")
	f.ack(cal, feed.Cursor, map[string]string{feed.Changes[1].Item.ID: "ev-new"})
	check("")

	// Back to a title it had.
	sched("- [ ] Essay {due}`2026-01-05`", "- [ ] A2 {due}`2026-02-02`", "- [ ] A1 {due}`2026-03-02`")
	check("changed Essay 2026-01-05 ev-A1")

	// Taking the title of one just removed is a removal and an addition.
	sched("- [ ] A2 {due}`2026-01-05`", "", "- [ ] A1 {due}`2026-03-02`")
	feed = check("removed Essay 2026-01-05 ev-A1, changed A2 2026-01-05 ev-A2")
	f.ack(cal, feed.Cursor, map[string]string{feed.Changes[0].Item.ID: ""})

	// Added and retitled before the target saw it.
	sched("- [ ] A2 {due}`2026-01-05`", "- [ ] Lab {due}`2026-02-09`", "- [ ] A1 {due}`2026-03-02`")
	sched("- [ ] A2 {due}`2026-01-05`", "- [ ] Lab 1 {due}`2026-02-09`", "- [ ] A1 {due}`2026-03-02`")
	check("added Lab 1 2026-02-09 ")
	// And removed again.
	sched("- [ ] A2 {due}`2026-01-05`", "", "- [ ] A1 {due}`2026-03-02`")
	check("")
	// A title one just removed had, still pending for the target.
	sched("- [ ] A2 {due}`2026-01-05`")
	sched("- [ ] A1 {due}`2026-01-05`")
	check("changed A1 2026-01-05 ev-new, removed A2 2026-01-05 ev-A2")
	if n := len(f.feed("ical").Changes); n != 1 {
		t.Errorf("a new target sees %d items", n)
	}
}

func TestFeedSurvivesRebuild(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write("T/Schedule.md", feedSchedule)
	first := f.feed("google-calendar")
	f.ack("google-calendar", first.Cursor, nil)

	// A rebuilt index and a newer parser read the same items: nothing to sync.
	if _, err := f.idx.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	f.db.DB.Exec(`UPDATE schedules SET parser = 0`)
	if err := f.s.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if feed := f.feed("google-calendar"); len(feed.Changes) != 0 {
		t.Fatalf("rebuild made changes: %+v", feed.Changes)
	}

	// Moving the file away removes its items.
	file, _ := f.v.Read("T/Schedule.md")
	file.Close()
	if _, err := f.v.Delete(ctx, "web", "T/Schedule.md", file.Hash); err != nil {
		t.Fatal(err)
	}
	if got := changesOf(f.feed("google-calendar")); len(got) != 3 || got["Quiz"] != "removed" {
		t.Fatalf("after delete: %v", got)
	}
	if snap, _ := f.s.Query(ctx, Filter{}); len(snap.Schedules) != 0 || len(snap.Items) != 0 {
		t.Errorf("still listed: %+v", snap)
	}
}

func TestAckRefuses(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write("T/Schedule.md", feedSchedule)
	cur := f.feed("google-calendar").Cursor
	var ie *InputError
	for name, call := range map[string]func() error{
		"bad target":   func() error { _, err := f.s.Ack(ctx, "Google Calendar", cur, nil); return err },
		"cursor ahead": func() error { _, err := f.s.Ack(ctx, "g", cur+1, nil); return err },
		"bad item id":  func() error { _, err := f.s.Ack(ctx, "g", cur, map[string]string{"not-an-id": "x"}); return err },
		"long event": func() error {
			_, err := f.s.Ack(ctx, "g", cur, map[string]string{"0123456789abcdef": strings.Repeat("x", 1025)})
			return err
		},
		"bad feed target": func() error { _, err := f.s.Changes(ctx, "../x"); return err },
	} {
		if err := call(); !errors.As(err, &ie) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ts, _ := f.s.Targets(ctx); len(ts) != 0 {
		t.Errorf("a refused ack made a target: %v", ts)
	}
}
