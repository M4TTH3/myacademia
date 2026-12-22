package schedule

import (
	"encoding/json"
	"os"
	"testing"
)

// Ticking a task here and in the web app (tasks.test.ts) changes its line
// the same way.
func TestTicks(t *testing.T) {
	b, err := os.ReadFile("testdata/ticks.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Src, Ticked, Unticked string
		Done                        bool
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		it, ok := parseTask(c.Src)
		if ok != (c.Ticked != "") || it.Done != c.Done {
			t.Errorf("%s: task %v, done %v", c.Name, ok, it.Done)
		}
		for done, want := range map[bool]string{true: c.Ticked, false: c.Unticked} {
			ch := Change{Done: &done}
			if done {
				ch.DoneDate = "2026-11-03"
			}
			if got, _ := Update(c.Src, 1, ch); got != want {
				t.Errorf("%s, done %v:\n%q\nwant\n%q", c.Name, done, got, want)
			}
		}
	}
}

// A date the line would hide is refused, not written and lost.
func TestHiddenDate(t *testing.T) {
	due := "2026-11-03"
	if got, err := Update("- [ ] a `b", 1, Change{Due: &due}); err != errHidden || got != "" {
		t.Errorf("%q, %v", got, err)
	}
	none := ""
	if got, err := Update("- [ ] a `b", 1, Change{Due: &none}); err != nil || got != "- [ ] a `b" {
		t.Errorf("%q, %v", got, err)
	}
}
