package schedule

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const samplePath = "Fall 2026/Schedule.md"

func sample(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../testdata/sample-vault/Fall 2026/Schedule.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func find(t *testing.T, items []Item, title string) Item {
	t.Helper()
	for _, it := range items {
		if it.Title == title {
			return it
		}
	}
	t.Fatalf("no item %q in %+v", title, items)
	return Item{}
}

func TestParseSample(t *testing.T) {
	doc := Parse(samplePath, sample(t))
	if doc.Title != "Fall 2026 schedule" {
		t.Errorf("title %q", doc.Title)
	}
	var codes []string
	for _, c := range doc.Courses {
		codes = append(codes, c.Code)
	}
	if !slices.Equal(codes, []string{"CS451", "CS480", "STAT341"}) {
		t.Fatalf("courses %v", codes)
	}
	cs451 := doc.Courses[0]
	if cs451.Name != "Data-Intensive Distributed Computing" || cs451.Line != 7 {
		t.Errorf("course %+v", cs451)
	}
	wantLinks := []Link{{"Lectures", "CS451/Lectures", true}, {"Piazza", "https://piazza.example.edu/cs451", false}, {"Learn", "https://learn.example.edu/cs451", false}}
	if !slices.Equal(cs451.Links, wantLinks) {
		t.Errorf("links %+v", cs451.Links)
	}
	if !slices.Equal(cs451.Weights, []Weight{{"Assignments", "50%"}, {"Midterm", "20%"}, {"Final exam", "30%"}}) {
		t.Errorf("weights %+v", cs451.Weights)
	}
	if !strings.HasPrefix(cs451.Notes, "- Lectures: Tue/Thu 10:00–11:20, MC 2066\n") || !strings.HasSuffix(cs451.Notes, "nothing after 72 h.") {
		t.Errorf("notes %q", cs451.Notes)
	}

	if len(doc.Items) != 15 {
		t.Fatalf("%d items", len(doc.Items))
	}
	mid := find(t, doc.Items, "Midterm")
	if mid.Course != "CS451" || mid.Due != "2026-11-10" || mid.Time != "19:00" || mid.Done || mid.Weight != "20%" || mid.WeightRow != "Midterm" || mid.Term != "Fall 2026" || mid.Path != samplePath {
		t.Errorf("midterm %+v", mid)
	}
	if text := strings.Split(sample(t), "\n")[mid.Line-1]; !strings.Contains(text, "Midterm") {
		t.Errorf("line %d is %q", mid.Line, text)
	}
	a2 := find(t, doc.Items, "A2 Bigram Relative Frequencies")
	if !a2.Done || a2.DoneDate != "2026-10-18" || a2.Due != "2026-10-19" || a2.Weight != "50%" || a2.WeightRow != "Assignments" {
		t.Errorf("a2 %+v", a2)
	}
	if it := find(t, doc.Items, "Project proposal"); it.Course != "CS480" || it.WeightRow != "Project" || it.Weight != "25%" {
		t.Errorf("proposal %+v", it)
	}
	ids := map[string]bool{}
	for _, it := range doc.Items {
		if !ValidID(it.ID) || ids[it.ID] {
			t.Fatalf("id %q", it.ID)
		}
		ids[it.ID] = true
	}
}

func TestParseCourses(t *testing.T) {
	text := strings.Join([]string{
		"# Term", // 1
		"- [ ] before any course {due}`2026-01-02`", // 2
		":::{schedule:course code=CS101} Intro",     // 3
		"Some text.",                                // 4
		"- [ ] A1 {weight}`Assignments`",            // 5
		"  more about A1",                           // 6
		"- Not a task",                              // 7
		"",                                          // 8
		"```{schedule:info}",                        // 9
		"weight: Assignments | 50%",                 // 10
		"```",                                       // 11
		"- [ ] A2 {weight}`Final`",                  // 12
		"",                                          // 13
		":::",                                       // 14
		":::{schedule:course} No code",              // 15
		"- [ ] lost",                                // 16
		":::",                                       // 17
		":::{schedule:course code=CS102} Not closed", // 18
		"- [ ] after", // 19
	}, "\r\n")
	doc := Parse("T/Schedule.md", text)
	if len(doc.Courses) != 1 || doc.Courses[0].Code != "CS101" || doc.Courses[0].Name != "Intro" {
		t.Fatalf("courses %+v", doc.Courses)
	}
	if n := doc.Courses[0].Notes; n != "Some text.\n- Not a task" {
		t.Errorf("notes %q", n)
	}
	var got []string
	for _, it := range doc.Items {
		got = append(got, fmt.Sprintf("%d %s %s %s %s", it.Line, it.Course, it.Title, it.WeightRow, it.Weight))
	}
	want := []string{"2  before any course  ", "5 CS101 A1 Assignments 50%", "12 CS101 A2  ", "16  lost  ", "19  after  "}
	if !slices.Equal(got, want) {
		t.Errorf("items\n got %q\nwant %q", got, want)
	}
}

func TestParseOddLines(t *testing.T) {
	text := strings.Join([]string{
		"---",
		"- [ ] in front matter {due}`2026-01-01`",
		"---",
		":::{schedule:course code=CS101} Intro",
		"```tasks",
		"- [ ] inside a code block {due}`2026-01-03`",
		"```",
		"> - [ ] quoted {due}`2026-01-04`",
		"1. [ ] numbered {due}`2026-01-05`",
		"    - [ ] indented {due}`2026-01-06`",
		"- [X] upper X {due}`2026-01-07` {done}`2026-01-06`",
		"- [-] cancelled {due}`2026-01-08`",
		"- [ ] code spans {due}`` 2026-01-09 ``",
		"- [ ] bad date {due}`2026-13-45`",
		"- [ ] {due}`2026-01-10` date first",
		"- [ ] evening {due}`2026-01-11` {time}`19:30`",
		"- [ ] ",
		"- [ ] extras {link}`Notes` {start}`2026-01-01` {due}`2026-01-12`",
		"- [ ] escaped \\{due}`2026-01-14`",
		"- [ ] in code `{due}`2026-01-15``",
		"-\t[ ]\ttabs\t{due}`2026-01-13`",
		"- [ ]no space",
		"* not a task",
		":::",
	}, "\n")
	doc := Parse("T/Schedule.md", text)
	var titles []string
	for _, it := range doc.Items {
		titles = append(titles, it.Title)
	}
	want := []string{"quoted", "numbered", "indented", "upper X", "cancelled", "code spans",
		"bad date {due}`2026-13-45`", "date first", "evening", "extras {link}`Notes`", "escaped \\{due}`2026-01-14`",
		"in code `{due}`2026-01-15``", "tabs"}
	if !slices.Equal(titles, want) {
		t.Fatalf("titles\n got %q\nwant %q", titles, want)
	}
	if it := find(t, doc.Items, "upper X"); !it.Done || it.DoneDate != "2026-01-06" {
		t.Errorf("upper X %+v", it)
	}
	if !find(t, doc.Items, "cancelled").Done {
		t.Error("cancelled is closed")
	}
	if it := find(t, doc.Items, "code spans"); it.Due != "2026-01-09" {
		t.Errorf("code spans %+v", it)
	}
	for _, s := range []string{"escaped \\{due}`2026-01-14`", "in code `{due}`2026-01-15``"} {
		if it := find(t, doc.Items, s); it.Due != "" {
			t.Errorf("not a call %+v", it)
		}
	}
	if it := find(t, doc.Items, "bad date {due}`2026-13-45`"); it.Due != "" {
		t.Errorf("bad date %+v", it)
	}
	if it := find(t, doc.Items, "evening"); it.Time != "19:30" {
		t.Errorf("evening %+v", it)
	}
	if it := find(t, doc.Items, "extras {link}`Notes`"); it.Start != "2026-01-01" || it.Due != "2026-01-12" {
		t.Errorf("extras %+v", it)
	}
	if it := find(t, doc.Items, "tabs"); it.Due != "2026-01-13" || it.Course != "CS101" || it.Line != 21 {
		t.Errorf("tabs %+v", it)
	}
}

func TestIDsSurviveEdits(t *testing.T) {
	before := ":::{schedule:course code=CS1} A\n- [ ] Quiz {due}`2026-01-01`\n- [ ] Quiz {due}`2026-02-01`\n:::\n"
	after := "# Title\n\n:::{schedule:course code=CS1} Renamed\n- [x] Quiz {due}`2026-01-05` {done}`2026-01-05`\n- [ ] Quiz {due}`2026-02-01`\n:::\n"
	a, b := Parse("S/Schedule.md", before).Items, Parse("S/Schedule.md", after).Items
	for i := range a {
		if a[i].ID != b[i].ID {
			t.Errorf("item %d: id %s became %s", i, a[i].ID, b[i].ID)
		}
	}
	if a[0].ID == a[1].ID {
		t.Error("two items with the same title share an id")
	}
	if other := Parse("Other/Schedule.md", before).Items; other[0].ID == a[0].ID {
		t.Error("ids do not depend on the file")
	}
}

func TestParseTime(t *testing.T) {
	for in, want := range map[string]string{"19:00": "19:00", "7:05 pm": "19:05", "12:00am": "00:00", "12:30 PM": "12:30", "9:00": "09:00", "24:00": "", "13:00 pm": "", "7": "", "7:00 pmx": ""} {
		got, ok := ParseTime(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
}

// parsedBy and parsedSum pin what Parse makes of the sample to parserVersion.
// Stored schedules are read again only when parserVersion goes up.
const parsedBy, parsedSum = 4, "b37ea5070156a7b9661ef8d793cc1ea2dd3595111dfc5948a5054c79489d2ce4"

func TestParserVersion(t *testing.T) {
	text := sample(t) + "\n:::{schedule:course code=CS489} NLP\n```{schedule:info}\nweight: A1-A3 | 3 * 9%\n```\n:::\n"
	doc := Parse(samplePath, text)
	if w := doc.Courses[len(doc.Courses)-1].Weights; len(w) != 1 || w[0].Weight != "3 * 9%" {
		t.Errorf("weights %+v", w)
	}
	b, _ := json.Marshal([]any{doc, doc.Items})
	sum := fmt.Sprintf("%x", sha256.Sum256(b))
	if parserVersion != parsedBy || sum != parsedSum {
		t.Errorf("Parse output changed: bump parserVersion, then pin it and %s here", sum)
	}
}

func TestParseTaskInANestedItem(t *testing.T) {
	text := ":::{schedule:course code=CS1} A\n```{schedule:info}\nweight: HW | 10%\n```\n" +
		"- - [ ] Inner {due}`2026-01-10` {weight}`HW`\n" +
		"1. > - [x] Quoted {done}`2026-01-02`\n" +
		":::\n"
	items := Parse("T/Schedule.md", text).Items
	if len(items) != 2 || items[0].Title != "Inner" || items[0].Weight != "10%" || items[0].Line != 5 ||
		items[1].Title != "Quoted" || !items[1].Done || items[1].Course != "CS1" {
		t.Fatalf("items %+v", items)
	}
	// Ticking it off changes only its box.
	out, err := Update(text, 5, Change{Done: ptr(true), DoneDate: "2026-01-09"})
	if err != nil || !strings.Contains(out, "- - [x] Inner {due}`2026-01-10` {weight}`HW` {done}`2026-01-09`\n") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestParseIsLinear guards against reading a schedule in time that grows
// with lines times deadlines. Four times the deadlines may take at most
// about four times as long.
func TestParseIsLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("times parses")
	}
	timeOf := func(n int) time.Duration {
		text := ":::{schedule:course code=CS1} A\n```{schedule:info}\nweight: HW | 1%\n```\n" +
			strings.Repeat("- [ ] a {weight}`HW`\nnote\n\n", n) + ":::\n"
		best := time.Duration(1 << 62)
		for range 3 {
			start := time.Now()
			if d := Parse("T/Schedule.md", text); len(d.Items) != n {
				t.Fatalf("%d items", len(d.Items))
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	small, big := timeOf(5000), timeOf(20000)
	if big > 10*small {
		t.Fatalf("5000 deadlines took %v and 20000 took %v", small, big)
	}
}
