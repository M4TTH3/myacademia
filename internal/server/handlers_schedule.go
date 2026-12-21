package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"myacademia/internal/schedule"
	"myacademia/internal/sessions"
	"myacademia/internal/vault"
)

// maxScheduleBody caps a schedule request. A sync may carry many event ids.
const maxScheduleBody = 256 << 10

var (
	errNotSchedule = &schedule.InputError{Msg: "path must be a Schedule.md"}
	errWhichFile   = &schedule.InputError{Msg: "more than one schedule has that course; give the path"}
)

func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	snap, err := s.schedule.Query(r.Context(), schedule.Filter{From: q.Get("from"), To: q.Get("to"), Course: q.Get("course"), Status: q.Get("status")})
	if err != nil {
		s.vaultError(w, r, "query schedule", err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

type addItemRequest struct {
	Path     string `json:"path"`
	Course   string `json:"course"`
	Title    string `json:"title"`
	Due      string `json:"due"`
	Time     string `json:"time"`
	Start    string `json:"start"`
	Weight   string `json:"weight"`
	BaseHash string `json:"baseHash"`
}

type itemWritten struct {
	Item schedule.Item `json:"item"`
	File vault.Written `json:"file"`
}

func (s *Server) addScheduleItem(w http.ResponseWriter, r *http.Request) {
	var req addItemRequest
	if !decodeJSON(w, r, maxScheduleBody, &req) {
		return
	}
	it, file, err := s.addItem(r.Context(), actor(r), req.Path, req.Course,
		schedule.NewItem{Title: req.Title, Due: req.Due, Time: req.Time, Start: req.Start, Weight: req.Weight}, req.BaseHash)
	if err != nil {
		s.vaultError(w, r, "add schedule item", err)
		return
	}
	writeJSON(w, http.StatusCreated, itemWritten{it, file})
}

type updateItemRequest struct {
	BaseHash string  `json:"baseHash"`
	Title    *string `json:"title"`
	Due      *string `json:"due"`
	Time     *string `json:"time"`
	Start    *string `json:"start"`
	Weight   *string `json:"weight"`
	Done     *bool   `json:"done"`
	DoneDate string  `json:"doneDate"`
}

func (s *Server) updateScheduleItem(w http.ResponseWriter, r *http.Request) {
	var req updateItemRequest
	if !decodeJSON(w, r, maxScheduleBody, &req) {
		return
	}
	it, file, err := s.updateItem(r.Context(), actor(r), r.PathValue("id"), schedule.Change{
		Title: req.Title, Due: req.Due, Time: req.Time, Start: req.Start, Weight: req.Weight, Done: req.Done, DoneDate: req.DoneDate,
	}, req.BaseHash)
	if err != nil {
		s.vaultError(w, r, "update schedule item", err)
		return
	}
	writeJSON(w, http.StatusOK, itemWritten{it, file})
}

func (s *Server) scheduleChanges(w http.ResponseWriter, r *http.Request) {
	feed, err := s.schedule.Changes(r.Context(), r.URL.Query().Get("target"))
	if err != nil {
		s.vaultError(w, r, "schedule changes", err)
		return
	}
	writeJSON(w, http.StatusOK, feed)
}

type syncRequest struct {
	Target string            `json:"target"`
	Cursor int64             `json:"cursor"`
	Events map[string]string `json:"events"`
}

func (s *Server) scheduleSync(w http.ResponseWriter, r *http.Request) {
	var req syncRequest
	if !decodeJSON(w, r, maxScheduleBody, &req) {
		return
	}
	t, err := s.schedule.Ack(r.Context(), req.Target, req.Cursor, req.Events)
	if err != nil {
		s.vaultError(w, r, "record schedule sync", err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// addItem adds a deadline under a course, through the normal write path.
// With no path it finds the one schedule that has the course.
func (s *Server) addItem(ctx context.Context, actor, p, course string, it schedule.NewItem, baseHash string) (schedule.Item, vault.Written, error) {
	if p == "" {
		files, err := s.schedule.FileWith(ctx, course)
		if err != nil {
			return schedule.Item{}, vault.Written{}, err
		}
		switch len(files) {
		case 0:
			return schedule.Item{}, vault.Written{}, schedule.ErrNoCourse
		case 1:
			p = files[0].Path
		default:
			return schedule.Item{}, vault.Written{}, errWhichFile
		}
	}
	var line int
	file, text, err := s.editSchedule(ctx, actor, p, baseHash, func(text string) (string, error) {
		out, n, err := schedule.Add(text, course, it)
		line = n
		return out, err
	})
	if err != nil {
		return schedule.Item{}, vault.Written{}, err
	}
	return itemAt(file.Path, text, line), file, nil
}

// updateItem edits the line of the item with id, through the normal write path.
func (s *Server) updateItem(ctx context.Context, actor, id string, c schedule.Change, baseHash string) (schedule.Item, vault.Written, error) {
	if !schedule.ValidID(id) {
		return schedule.Item{}, vault.Written{}, schedule.ErrNoItem
	}
	known, err := s.schedule.Item(ctx, id)
	if err != nil {
		return schedule.Item{}, vault.Written{}, err
	}
	var line int
	file, text, err := s.editSchedule(ctx, actor, known.Path, baseHash, func(text string) (string, error) {
		for _, it := range schedule.Parse(known.Path, text).Items {
			if it.ID != id {
				continue
			}
			if c.Done != nil && *c.Done && !it.Done && c.DoneDate == "" {
				c.DoneDate = time.Now().Format("2006-01-02")
			}
			line = it.Line
			return schedule.Update(text, it.Line, c)
		}
		return "", schedule.ErrNoItem
	})
	if err != nil {
		return schedule.Item{}, vault.Written{}, err
	}
	return itemAt(file.Path, text, line), file, nil
}

// editSchedule reads a schedule, checks baseHash against it, and writes
// what edit makes of its text with that hash, so leases and conflicts work
// as for any write.
func (s *Server) editSchedule(ctx context.Context, actor, p, baseHash string, edit func(string) (string, error)) (vault.Written, string, error) {
	p, err := vault.Clean(p)
	if err != nil {
		return vault.Written{}, "", err
	}
	if !schedule.IsSchedule(p) {
		return vault.Written{}, "", errNotSchedule
	}
	data, hash, err := s.readAll(p, maxTextInJSON)
	if err != nil {
		return vault.Written{}, "", err
	}
	if baseHash != hash {
		reason := "changed"
		if baseHash == "" {
			reason = "base_required"
		}
		return vault.Written{}, "", &vault.ConflictError{Current: hash, Reason: reason}
	}
	if !utf8.Valid(data) {
		return vault.Written{}, "", errNotSchedule
	}
	text, err := edit(string(data))
	if err != nil {
		return vault.Written{}, "", err
	}
	file, err := s.vault.Write(ctx, actor, p, strings.NewReader(text), hash)
	if err == nil {
		s.touched(ctx, actor, file.Path, sessions.Edited)
	}
	return file, text, err
}

func itemAt(p, text string, line int) schedule.Item {
	for _, it := range schedule.Parse(p, text).Items {
		if it.Line == line {
			return it
		}
	}
	return schedule.Item{}
}

// describeScheduleError maps the schedule's own errors. Their messages are fixed.
func describeScheduleError(err error) (int, problem, bool) {
	var ie *schedule.InputError
	switch {
	case errors.As(err, &ie):
		return http.StatusBadRequest, problem{Error: ie.Msg, Code: "bad_request"}, true
	case errors.Is(err, schedule.ErrNoItem):
		return http.StatusNotFound, problem{Error: "no such item in the schedule", Code: "not_found"}, true
	case errors.Is(err, schedule.ErrNoCourse):
		return http.StatusNotFound, problem{Error: "no such course in the schedule", Code: "not_found"}, true
	}
	return 0, problem{}, false
}
