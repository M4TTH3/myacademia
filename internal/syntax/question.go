package syntax

// Question is a :::{question} block of a note.
type Question struct {
	Number    int // from 1
	Text      string
	Line, End int    // End is 0 if the block is not closed
	Boxes     []Node // the :::{box} blocks in it
}

func isQuestion(n Node) bool { return n.Form == Container && n.Name == "question" && n.Err == "" }

// Questions lists the note's questions, in order.
func (d Doc) Questions() []Question {
	var out []Question
	heads := d.Headings
	for _, n := range d.Nodes {
		if n.Form == Container && n.Name == "box" && n.Err == "" && len(out) > 0 {
			// A box of a refused question is in no question here.
			if q := &out[len(out)-1]; q.End == 0 || n.Line < q.End {
				q.Boxes = append(q.Boxes, n)
			}
			continue
		}
		if !isQuestion(n) {
			continue
		}
		for len(heads) > 0 && (heads[0].Question == 0 || heads[0].Line < n.Line) {
			heads = heads[1:]
		}
		if len(heads) > 0 {
			out = append(out, Question{Number: heads[0].Question, Text: heads[0].Text, Line: n.Line, End: n.End})
		}
	}
	return out
}
