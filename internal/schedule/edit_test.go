package schedule

import (
	"errors"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

// onlyLineChanged checks that b is a with line n (from 1) swapped for want.
func onlyLineChanged(t *testing.T, a, b string, n int, want string) {
	t.Helper()
	al, bl := strings.SplitAfter(a, "\n"), strings.SplitAfter(b, "\n")
	if len(al) != len(bl) {
		t.Fatalf("line count %d, want %d", len(bl), len(al))
	}
	for i := range al {
		switch {
		case i == n-1 && strings.TrimRight(bl[i], "\r\n") != want:
			t.Errorf("line %d\n got %q\nwant %q", n, bl[i], want)
		case i != n-1 && al[i] != bl[i]:
			t.Errorf("line %d changed: %q to %q", i+1, al[i], bl[i])
		}
	}
}

func TestUpdateLine(t *testing.T) {
	text := "# T\n## CS1 - A\n- [ ] A3  Inverted Index {due}`2026-10-26` {time}`19:00` #hw\nlast line\n"
	cases := []struct {
		name string
		c    Change
		want string
	}{
		{"done", Change{Done: ptr(true), DoneDate: "2026-10-25"}, "- [x] A3  Inverted Index {due}`2026-10-26` {time}`19:00` #hw {done}`2026-10-25`"},
		{"due moves in place", Change{Due: ptr("2026-11-02")}, "- [ ] A3  Inverted Index {due}`2026-11-02` {time}`19:00` #hw"},
		{"time cleared", Change{Time: ptr("")}, "- [ ] A3  Inverted Index {due}`2026-10-26` #hw"},
		{"time in words", Change{Time: ptr("4:00 pm")}, "- [ ] A3  Inverted Index {due}`2026-10-26` {time}`16:00` #hw"},
		{"start before due", Change{Start: ptr("2026-10-12")}, "- [ ] A3  Inverted Index {start}`2026-10-12` {due}`2026-10-26` {time}`19:00` #hw"},
		{"due cleared", Change{Due: ptr("")}, "- [ ] A3  Inverted Index {time}`19:00` #hw"},
		{"title, tags included", Change{Title: ptr("A3 Search")}, "- [ ] A3 Search {due}`2026-10-26` {time}`19:00`"},
		{"nothing", Change{}, "- [ ] A3  Inverted Index {due}`2026-10-26` {time}`19:00` #hw"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Update(text, 3, tc.c)
			if err != nil {
				t.Fatal(err)
			}
			onlyLineChanged(t, text, got, 3, tc.want)
		})
	}
}

func TestUpdateAddsMissingFields(t *testing.T) {
	cases := []struct {
		line string
		c    Change
		want string
	}{
		{"- [ ] Quiz", Change{Due: ptr("2026-01-02"), Time: ptr("9:00")}, "- [ ] Quiz {due}`2026-01-02` {time}`09:00`"},
		{"- [ ] Quiz {done}`2026-01-01`", Change{Due: ptr("2026-01-02")}, "- [ ] Quiz {due}`2026-01-02` {done}`2026-01-01`"},
		{"- [ ] Quiz {due}`2026-01-02` {done}`2026-01-01`", Change{Time: ptr("10:00")}, "- [ ] Quiz {due}`2026-01-02` {time}`10:00` {done}`2026-01-01`"},
		{"- [ ] {due}`2026-01-02` Quiz extra", Change{Title: ptr("Test")}, "- [ ] {due}`2026-01-02` Test"},
		{"- [ ] Quiz {due}`2026-01-02` more {time}`10:00` words", Change{Title: ptr("Test")}, "- [ ] Test {due}`2026-01-02` {time}`10:00`"},
		{"> - [x] Quoted {due}`2026-01-02` {done}`2026-01-01`  ", Change{Done: ptr(false)}, "> - [ ] Quoted {due}`2026-01-02`  "},
		{"- [x] Kept {due}`2026-01-02` {done}`2026-01-01`", Change{Done: ptr(true)}, "- [x] Kept {due}`2026-01-02` {done}`2026-01-01`"},
		{"- [-] Cancelled", Change{Done: ptr(true), DoneDate: "2026-01-03"}, "- [x] Cancelled {done}`2026-01-03`"},
	}
	for _, tc := range cases {
		got, err := Update(tc.line, 1, tc.c)
		if err != nil {
			t.Fatalf("%q: %v", tc.line, err)
		}
		if got != tc.want {
			t.Errorf("%q\n got %q\nwant %q", tc.line, got, tc.want)
		}
	}
}

func TestUpdateRoundTrip(t *testing.T) {
	text := sample(t)
	doc := Parse(samplePath, text)
	for _, it := range doc.Items {
		done, err := Update(text, it.Line, Change{Done: ptr(!it.Done), DoneDate: "2026-12-19"})
		if err != nil {
			t.Fatal(err)
		}
		back, err := Update(done, it.Line, Change{Done: ptr(it.Done), DoneDate: it.DoneDate})
		if err != nil {
			t.Fatal(err)
		}
		if back != text {
			t.Fatalf("%s: tick and untick changed the file", it.Title)
		}
		if got := Parse(samplePath, done).Items; got[indexOf(doc.Items, it.ID)].Done == it.Done || got[indexOf(doc.Items, it.ID)].ID != it.ID {
			t.Fatalf("%s: not ticked", it.Title)
		}
	}
}

func indexOf(items []Item, id string) int {
	for i, it := range items {
		if it.ID == id {
			return i
		}
	}
	return -1
}

func TestUpdateKeepsCRLF(t *testing.T) {
	text := "## CS1 - A\r\n- [ ] Quiz {due}`2026-01-02`\r\n| a | b |\r\n"
	got, err := Update(text, 2, Change{Done: ptr(true), DoneDate: "2026-01-01"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "## CS1 - A\r\n- [x] Quiz {due}`2026-01-02` {done}`2026-01-01`\r\n| a | b |\r\n"; got != want {
		t.Fatalf("got %q", got)
	}
}

func TestUpdateRefuses(t *testing.T) {
	text := "## CS1\n- [ ] Quiz\nplain\n"
	var ie *InputError
	for name, c := range map[string]Change{
		"empty title":    {Title: ptr("  ")},
		"two lines":      {Title: ptr("a\nb")},
		"call in it":     {Title: ptr("Quiz {due}`2026-01-01`")},
		"link in it":     {Title: ptr("See {link}`Notes`")},
		"bad call":       {Title: ptr("Quiz {nope}`x`")},
		"obsidian date":  {Title: ptr("Quiz 📅 2026-01-01")},
		"obsidian link":  {Title: ptr("Quiz [[Notes]]")},
		"open backtick":  {Title: ptr("Quiz `x")},
		"bad due":        {Due: ptr("2026-02-30")},
		"bad time":       {Time: ptr("25:00")},
		"no done date":   {Done: ptr(true)},
		"bad done date":  {Done: ptr(true), DoneDate: "yesterday"},
		"bad start date": {Start: ptr("soon")},
	} {
		if _, err := Update(text, 2, c); !errors.As(err, &ie) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, line := range []int{0, 3, 9} {
		if _, err := Update(text, line, Change{Done: ptr(false)}); !errors.Is(err, ErrNoItem) {
			t.Errorf("line %d: %v", line, err)
		}
	}
}

func TestAdd(t *testing.T) {
	text := sample(t)
	cases := []struct {
		course string
		it     NewItem
		after  string // the line the new one follows
	}{
		{"CS451", NewItem{Title: "A4b Pagerank", Due: "2026-11-05", Time: "4:00 pm"}, "- [ ] A4 Graph Algorithms {due}`2026-11-04`"},
		{"cs480", NewItem{Title: "A0 Setup", Due: "2026-09-01"}, ""},
		{"STAT341", NewItem{Title: "Take-home final"}, "- [ ] A2 Bootstrap {due}`2026-11-19`"},
		{"CS451", NewItem{Title: "Bonus", Start: "2026-12-01", Due: "2026-12-20"}, "- [ ] Final exam {due}`2026-12-15`"},
	}
	for _, tc := range cases {
		got, line, err := Add(text, tc.course, tc.it)
		if err != nil {
			t.Fatal(err)
		}
		gl := strings.Split(got, "\n")
		if !strings.HasPrefix(gl[line-1], "- [ ] "+tc.it.Title) {
			t.Fatalf("%s: line %d is %q", tc.it.Title, line, gl[line-1])
		}
		if tc.after != "" && gl[line-2] != tc.after {
			t.Errorf("%s: after %q", tc.it.Title, gl[line-2])
		}
		// Every other line is as it was.
		if strings.Join(append(gl[:line-1:line-1], gl[line:]...), "\n") != text {
			t.Errorf("%s: the rest of the file changed", tc.it.Title)
		}
		it := find(t, Parse(samplePath, got).Items, tc.it.Title)
		if it.Due != tc.it.Due || it.Start != tc.it.Start || it.Line != line || it.Done {
			t.Errorf("parsed back as %+v", it)
		}
	}
	added := find(t, Parse(samplePath, mustAdd(t, text, "CS451", NewItem{Title: "A4b Pagerank", Due: "2026-11-05", Time: "4:00 pm"})).Items, "A4b Pagerank")
	if added.Time != "16:00" || added.Weight != "" {
		t.Errorf("%+v", added)
	}
}

func mustAdd(t *testing.T, text, course string, it NewItem) string {
	t.Helper()
	got, _, err := Add(text, course, it)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAddToEmptyCourse(t *testing.T) {
	cases := []struct{ text, want string }{
		{"## CS1 - A\n- Office hours: Mon\n\n| Item | Weight |\n| - | - |\n| Quiz | 5% |\n",
			"## CS1 - A\n- Office hours: Mon\n\n- [ ] Quiz {due}`2026-01-02`\n\n| Item | Weight |\n| - | - |\n| Quiz | 5% |\n"},
		{"## CS1 - A\n## CS2 - B\n", "## CS1 - A\n- [ ] Quiz {due}`2026-01-02`\n\n## CS2 - B\n"},
		{"## CS1 - A\r\n- Lectures: Tue", "## CS1 - A\r\n- Lectures: Tue\r\n\r\n- [ ] Quiz {due}`2026-01-02`"},
		{"## CS1 - A\n- [ ] Old {due}`2026-02-01`", "## CS1 - A\n- [ ] Quiz {due}`2026-01-02`\n- [ ] Old {due}`2026-02-01`"},
		{"## CS1 - A\n- [ ] Old {due}`2025-02-01`", "## CS1 - A\n- [ ] Old {due}`2025-02-01`\n- [ ] Quiz {due}`2026-01-02`"},
		{"## CS1 - A\n> - [ ] Old\n>     - [ ] Sub {due}`2027-01-01`\n", "## CS1 - A\n> - [ ] Old\n>     - [ ] Sub {due}`2027-01-01`\n> - [ ] Quiz {due}`2026-01-02`\n"},
	}
	for _, tc := range cases {
		got, line, err := Add(tc.text, "CS1", NewItem{Title: "Quiz", Due: "2026-01-02"})
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%q\n got %q\nwant %q", tc.text, got, tc.want)
		}
		if it := find(t, Parse("", got).Items, "Quiz"); it.Line != line {
			t.Errorf("%q: line %d, parsed at %d", tc.text, line, it.Line)
		}
	}
}

func TestAddRefuses(t *testing.T) {
	if _, _, err := Add("## CS1\n", "CS2", NewItem{Title: "Quiz"}); !errors.Is(err, ErrNoCourse) {
		t.Errorf("unknown course: %v", err)
	}
	var ie *InputError
	if _, _, err := Add("## CS1\n", "CS1", NewItem{Title: "Quiz", Due: "tomorrow"}); !errors.As(err, &ie) {
		t.Errorf("bad due: %v", err)
	}
}
