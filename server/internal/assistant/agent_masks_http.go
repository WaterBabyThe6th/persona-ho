package assistant

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/db"
)

const agentMaskBodyLimit = 512 << 10

func writeAgentMaskJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeAgentMaskErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errAgentMaskValidation):
		apierr.Write(w, http.StatusBadRequest, err)
	case errors.Is(err, db.ErrNotFound):
		apierr.Write(w, http.StatusNotFound, err)
	case errors.Is(err, db.ErrConflict):
		apierr.Write(w, http.StatusConflict, err)
	default:
		apierr.Write(w, http.StatusInternalServerError, err)
	}
}

func (s *Service) agentMaskRoutes() {
	s.handle("GET /api/v1/agent-skills", func(w http.ResponseWriter, r *http.Request) {
		skills, err := s.listAgentSkills(r.Context())
		if err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		if skills == nil {
			skills = []db.AgentSkill{}
		}
		apierr.WriteJSON(w, map[string]any{"skills": skills})
	})

	s.handle("POST /api/v1/agent-skills", func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot manage agent skills"))
			return
		}
		var in db.AgentSkill
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, agentMaskBodyLimit)).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		created, err := s.createAgentSkill(r.Context(), in)
		if err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		writeAgentMaskJSON(w, http.StatusCreated, map[string]any{"skill": created})
	})

	s.handle("GET /api/v1/agent-skills/{id}", func(w http.ResponseWriter, r *http.Request) {
		skill, err := s.getAgentSkill(r.Context(), r.PathValue("id"))
		if err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"skill": skill})
	})

	s.handle("PUT /api/v1/agent-skills/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot manage agent skills"))
			return
		}
		var in db.AgentSkill
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, agentMaskBodyLimit)).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		updated, err := s.updateAgentSkill(r.Context(), r.PathValue("id"), in)
		if err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"skill": updated})
	})

	s.handle("DELETE /api/v1/agent-skills/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot manage agent skills"))
			return
		}
		id := r.PathValue("id")
		if err := s.deleteAgentSkill(r.Context(), id); err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"ok": true, "id": id})
	})

	s.handle("GET /api/v1/agent-masks", func(w http.ResponseWriter, r *http.Request) {
		masks, err := s.listAgentMasks(r.Context())
		if err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		if masks == nil {
			masks = []db.AgentMask{}
		}
		apierr.WriteJSON(w, map[string]any{"masks": masks})
	})

	s.handle("POST /api/v1/agent-masks", func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot manage agent masks"))
			return
		}
		var in db.AgentMask
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, agentMaskBodyLimit)).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		created, err := s.createAgentMask(r.Context(), in)
		if err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		writeAgentMaskJSON(w, http.StatusCreated, map[string]any{"mask": created})
	})

	s.handle("GET /api/v1/agent-masks/{id}", func(w http.ResponseWriter, r *http.Request) {
		mask, err := s.getAgentMask(r.Context(), r.PathValue("id"))
		if err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"mask": mask})
	})

	s.handle("PUT /api/v1/agent-masks/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot manage agent masks"))
			return
		}
		var in db.AgentMask
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, agentMaskBodyLimit)).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		updated, err := s.updateAgentMask(r.Context(), r.PathValue("id"), in)
		if err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"mask": updated})
	})

	s.handle("DELETE /api/v1/agent-masks/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot manage agent masks"))
			return
		}
		id := r.PathValue("id")
		if err := s.deleteAgentMask(r.Context(), id); err != nil {
			writeAgentMaskErr(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"ok": true, "id": id})
	})
}
