package api

import (
	"net/http"
	"time"
	"tts-comparision/internal/models"
)

func (s *Server) Health(w http.ResponseWriter, r *http.Request) {
	dbVersion, err := s.DB.Version(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	response := models.Health{
		Status:       "Ok",
		CurrentTime:  time.Now().UTC().String(),
		Uptime:       time.Since(s.Started).String(),
		Version:      "1.0",
		DatabaseInfo: dbVersion,
	}
	writeJSON(w, http.StatusOK, response)
}
