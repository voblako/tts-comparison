package api

import (
	"log/slog"
	"net/http"
)

func (s *Server) GetLeaderboard(w http.ResponseWriter, r *http.Request) {
	entries, err := s.DB.GetLeaderboard(r.Context())
	if err != nil {
		slog.Error("get leaderboard", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "could not load leaderboard")
		return
	}
	writeJSON(w, http.StatusOK, entries)
}
