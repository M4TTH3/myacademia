package schedule

import (
	"errors"
	"strings"
	"testing"

	"myacademia/internal/syntax"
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
		{"CS451", NewItem{Title: "A4b Pagerank", Due: "2026-11-05", Time: "4:00 pm", Weight: "Assignments"}, "- [ ] A4 Graph Algorithms {due}`2026-11-04` {weight}`Assignments`"},
		{"cs480", NewItem{Title: "A0 Setup", Due: "2026-09-01"}, ""},
		{"STAT341", NewItem{Title: "Take-home final"}, "- [ ] A2 Bootstrap {due}`2026-11-19` {weight}`Assignments`"},
		{"CS451", NewItem{Title: "Bonus", Start: "2026-12-01", Due: "2026-12-20"}, "- [ ] Final exam {due}`2026-12-15` {weight}`Final exam`"},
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
	got := mustAdd(t, text, "CS451", NewItem{Title: "A4b Pagerank", Due: "2026-11-05", Time: "4:00 pm", Weight: " Assignments "})
	added := find(t, Parse(samplePath, got).Items, "A4b Pagerank")
	if added.Time != "16:00" || added.Weight != "50%" || added.WeightRow != "Assignments" {
		t.Errorf("%+v", added)
	}
	if !strings.Contains(got, "- [ ] A4b Pagerank {due}`2026-11-05` {time}`16:00` {weight}`Assignments`\n") {
		t.Error("fields not in order")
	}
	if p := syntax.Parse(got).Problems; len(p) > 0 {
		t.Errorf("problems %+v", p)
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
	const open = ":::{schedule:course code=CS1} A"
	cases := []struct{ text, want string }{
		{open + "\n```{schedule:info}\nweight: Quiz | 5%\n```\n- Office hours: Mon\n\n:::\n",
			open + "\n```{schedule:info}\nweight: Quiz | 5%\n```\n- Office hours: Mon\n\n- [ ] Quiz {due}`2026-01-02`\n\n:::\n"},
		{open + "\n:::\n:::{schedule:course code=CS2} B\n:::\n", open + "\n- [ ] Quiz {due}`2026-01-02`\n:::\n:::{schedule:course code=CS2} B\n:::\n"},
		{open + "\r\n- Lectures: Tue\r\n:::", open + "\r\n- Lectures: Tue\r\n\r\n- [ ] Quiz {due}`2026-01-02`\r\n:::"},
		{open + "\n- [ ] Old {due}`2026-02-01`\n:::", open + "\n- [ ] Quiz {due}`2026-01-02`\n- [ ] Old {due}`2026-02-01`\n:::"},
		{open + "\n- [ ] Old {due}`2025-02-01`\n:::", open + "\n- [ ] Old {due}`2025-02-01`\n- [ ] Quiz {due}`2026-01-02`\n:::"},
		{open + "\n> - [ ] Old\n>     - [ ] Sub {due}`2027-01-01`\n:::\n", open + "\n> - [ ] Old\n>     - [ ] Sub {due}`2027-01-01`\n> - [ ] Quiz {due}`2026-01-02`\n:::\n"},
	}
	for _, tc := range cases {
		got, line, err := Add(tc.text, "CS1", NewItem{Title: "Quiz", Due: "2026-01-02"})
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%q\n got %q\nwant %q", tc.text, got, tc.want)
		}
		if it := find(t, Parse("", got).Items, "Quiz"); it.Line != line || it.Course != "CS1" {
			t.Errorf("%q: line %d, parsed at %d in %q", tc.text, line, it.Line, it.Course)
		}
	}
}

func TestAddRefuses(t *testing.T) {
	const text = ":::{schedule:course code=CS1}\n```{schedule:info}\nweight: Quizzes | 5%\n```\n:::\n## CS2 - Old format\n"
	if _, _, err := Add(text, "CS2", NewItem{Title: "Quiz"}); !errors.Is(err, ErrNoCourse) {
		t.Errorf("unknown course: %v", err)
	}
	var ie *InputError
	for name, it := range map[string]NewItem{
		"bad due":    {Title: "Quiz", Due: "tomorrow"},
		"no row":     {Title: "Quiz", Weight: "Quiz"},
		"other case": {Title: "Quiz", Weight: "quizzes"},
	} {
		if _, _, err := Add(text, "CS1", it); !errors.As(err, &ie) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUpdateWeight(t *testing.T) {
	text := sample(t)
	a3 := find(t, Parse(samplePath, text).Items, "A3 Inverted Index")
	got, err := Update(text, a3.Line, Change{Weight: ptr("Midterm")})
	if err != nil {
		t.Fatal(err)
	}
	if it := find(t, Parse(samplePath, got).Items, "A3 Inverted Index"); it.WeightRow != "Midterm" || it.Weight != "20%" {
		t.Errorf("%+v", it)
	}
	got, err = Update(got, a3.Line, Change{Weight: ptr(""), Done: ptr(true), DoneDate: "2026-10-20"})
	if err != nil {
		t.Fatal(err)
	}
	if line := strings.Split(got, "\n")[a3.Line-1]; line != "- [x] A3 Inverted Index {due}`2026-10-26` {done}`2026-10-20`" {
		t.Errorf("line %q", line)
	}
	var ie *InputError
	for _, row := range []string{"Project", "midterm"} {
		if _, err := Update(text, a3.Line, Change{Weight: ptr(row)}); !errors.As(err, &ie) {
			t.Errorf("%s: %v", row, err)
		}
	}
	// A deadline outside a course has no rows.
	if _, err := Update("- [ ] Loose\n", 1, Change{Weight: ptr("Assignments")}); !errors.As(err, &ie) {
		t.Errorf("outside a course: %v", err)
	}
}

func TestAddKeepsSubItemsWithTheirTask(t *testing.T) {
	text := ":::{schedule:course code=CS1} A\n" +
		"- [ ] A1 {due}`2026-01-10`\n" +
		"  - [ ] read chapter 2\n" +
		"  - hand in on paper\n" +
		"- [ ] A2 {due}`2026-02-10`\n" +
		"  - group work\n" +
		":::\n"
	got, line, err := Add(text, "CS1", NewItem{Title: "A3", Due: "2026-03-10"})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(text, "  - group work\n", "  - group work\n- [ ] A3 {due}`2026-03-10`\n", 1)
	if got != want || line != 7 {
		t.Fatalf("line %d:\n%s", line, got)
	}
	// Before a later deadline, above it and so after the earlier one's sub-items.
	got, line, err = Add(text, "CS1", NewItem{Title: "A1b", Due: "2026-01-20"})
	if err != nil {
		t.Fatal(err)
	}
	want = strings.Replace(text, "- [ ] A2", "- [ ] A1b {due}`2026-01-20`\n- [ ] A2", 1)
	if got != want || line != 5 {
		t.Fatalf("line %d:\n%s", line, got)
	}
	if p := syntax.Parse(got).Problems; len(p) > 0 {
		t.Fatalf("problems %+v", p)
	}
}

func TestAddAtTheOutermostLevel(t *testing.T) {
	text := ":::{schedule:course code=CS1} A\n" +
		"- Assignments\n" +
		"  - [ ] A1 {due}`2026-01-10`\n" +
		"- [ ] Final {due}`2026-04-01`\n" +
		":::\n"
	got, line, err := Add(text, "CS1", NewItem{Title: "Report", Due: "2026-05-01"})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(text, "- [ ] Final {due}`2026-04-01`\n", "- [ ] Final {due}`2026-04-01`\n- [ ] Report {due}`2026-05-01`\n", 1)
	if got != want || line != 5 {
		t.Fatalf("line %d:\n%s", line, got)
	}
}
