package schedule

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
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
	if cs451.Name != "Data-Intensive Distributed Computing" {
		t.Errorf("name %q", cs451.Name)
	}
	wantLinks := []Link{{"Lectures", "CS451/Lectures", true}, {"Piazza", "https://piazza.example.edu/cs451", false}, {"Learn", "https://learn.example.edu/cs451", false}}
	if !slices.Equal(cs451.Links, wantLinks) {
		t.Errorf("links %+v", cs451.Links)
	}
	var labels []string
	for _, d := range cs451.Details {
		labels = append(labels, d.Label)
	}
	if !slices.Equal(labels, []string{"Lectures", "Office hours", "Late policy"}) || cs451.Details[0].Text != "Tue/Thu 10:00–11:20, MC 2066" {
		t.Errorf("details %+v", cs451.Details)
	}
	if !slices.Equal(cs451.Weights, []Weight{{"Assignments", "50%"}, {"Midterm", "20%"}, {"Final exam", "30%"}}) {
		t.Errorf("weights %+v", cs451.Weights)
	}

	if len(doc.Items) != 15 {
		t.Fatalf("%d items", len(doc.Items))
	}
	mid := find(t, doc.Items, "Midterm")
	if mid.Course != "CS451" || mid.Due != "2026-11-10" || mid.Time != "19:00" || mid.Done || mid.Weight != "20%" || mid.Term != "Fall 2026" || mid.Path != samplePath {
		t.Errorf("midterm %+v", mid)
	}
	if text := strings.Split(sample(t), "\n")[mid.Line-1]; !strings.Contains(text, "Midterm") {
		t.Errorf("line %d is %q", mid.Line, text)
	}
	a2 := find(t, doc.Items, "A2 Bigram Relative Frequencies")
	if !a2.Done || a2.DoneDate != "2026-10-18" || a2.Due != "2026-10-19" || a2.Weight != "50%" || a2.WeightRow != "Assignments" {
		t.Errorf("a2 %+v", a2)
	}
	for title, want := range map[string]string{"Project proposal": "Project", "Quiz 1": "Quizzes", "Final exam": "Final exam", "A1 Monte Carlo": "Assignments"} {
		if it := find(t, doc.Items, title); it.WeightRow != want {
			t.Errorf("%s counts toward %q, want %q", title, it.WeightRow, want)
		}
	}
	ids := map[string]bool{}
	for _, it := range doc.Items {
		if !ValidID(it.ID) || ids[it.ID] {
			t.Fatalf("id %q", it.ID)
		}
		ids[it.ID] = true
	}
}

func TestParseOddLines(t *testing.T) {
	text := strings.Join([]string{
		"---",
		"- [ ] in front matter {due}`2026-01-01`",
		"---",
		"# Term",
		"- [ ] before any course {due}`2026-01-02`",
		"## CS101: Intro",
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
		"### Assignments",
		"- [ ] under a sub-heading",
	}, "\r\n")
	doc := Parse("T/Schedule.md", text)
	var titles []string
	for _, it := range doc.Items {
		titles = append(titles, it.Title)
	}
	want := []string{"before any course", "quoted", "numbered", "indented", "upper X", "cancelled", "code spans",
		"bad date {due}`2026-13-45`", "date first", "evening", "extras {link}`Notes`", "escaped \\{due}`2026-01-14`",
		"in code `{due}`2026-01-15``", "tabs", "under a sub-heading"}
	if !slices.Equal(titles, want) {
		t.Fatalf("titles\n got %q\nwant %q", titles, want)
	}
	if doc.Title != "Term" || len(doc.Courses) != 1 || doc.Courses[0].Code != "CS101" || doc.Courses[0].Name != "Intro" {
		t.Errorf("doc %+v", doc)
	}
	if it := find(t, doc.Items, "before any course"); it.Course != "" || it.Line != 5 {
		t.Errorf("preamble %+v", it)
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
	if it := find(t, doc.Items, "tabs"); it.Due != "2026-01-13" || it.Course != "CS101" {
		t.Errorf("tabs %+v", it)
	}
}

func TestIDsSurviveEdits(t *testing.T) {
	before := "## CS1 - A\n- [ ] Quiz {due}`2026-01-01`\n- [ ] Quiz {due}`2026-02-01`\n"
	after := "# Title\n\n## CS1 - Renamed\n- [x] Quiz {due}`2026-01-05` {done}`2026-01-05`\n- [ ] Quiz {due}`2026-02-01`\n"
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

func TestMatchWeight(t *testing.T) {
	ws := []Weight{{"A0", "2%"}, {"Case studies (best 6 of 7)", "50%"}, {"Final", "40%"}, {"Final project", "15%"}, {"Quizzes (best 3 of 4)", "40%"}, {"Project Proposal", "5%"}}
	for title, want := range map[string]string{
		"A0 Introduction": "A0", "Case 3 Basketball": "Case studies (best 6 of 7)", "Final exam": "Final",
		"Final project report": "Final project", "Quiz 2": "Quizzes (best 3 of 4)", "Guest reflection": "",
		"Project proposal draft": "Project Proposal", "Project team list": "", "Project presentation": "",
	} {
		if _, row := matchWeight(ws, title); row != want {
			t.Errorf("%s: %q, want %q", title, row, want)
		}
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

func TestCells(t *testing.T) {
	got := cells(`| A1\|A2 | 6 \* 9% | \_x\_ \\ | C:\dir |`)
	want := []string{"A1|A2", "6 * 9%", `_x_ \`, `C:\dir`}
	if !slices.Equal(got, want) {
		t.Errorf("cells = %q, want %q", got, want)
	}
}

// parsedBy and parsedSum pin what Parse makes of the sample to parserVersion.
// Stored schedules are read again only when parserVersion goes up.
const parsedBy, parsedSum = 3, "fc3006858bb4576adcec4dbbad112b549a4606071b58c0638609a16065819a24"

func TestParserVersion(t *testing.T) {
	text := sample(t) + "\n## CS489 - NLP\n\n| Item | Weight |\n| --- | --- |\n| A1-A3 | 3 \\* 9% |\n"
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
