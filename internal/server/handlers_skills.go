package server

import (
	"net/http"

	"myacademia/internal/skills"
)

// listSkills lists the skill folders, with why Claude does not get a skill
// when it breaks a rule.
func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) {
	all, err := skills.List(s.vault)
	if err != nil {
		s.internalError(w, r, "list skills", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": all})
}

// serveMCP is Claude's door. The handler checks the bearer key itself.
func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) { s.mcp.ServeHTTP(w, r) }
