package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/plans"
	"github.com/torrin-app/torrin/shared/usenet/download"
)

func (s *Server) setUsenetCreds(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	if !plans.CanBYOK(middleware.GetPlan(r).ID) {
		web.WriteError(w, 403, "bring-your-own usenet requires a paid plan")
		return
	}
	var c auth.UsenetCreds
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil || c.Host == "" {
		web.WriteError(w, 400, "host required")
		return
	}
	if c.Password == "" {
		if existing, err := s.Users.GetUsenetCreds(r.Context(), user.ID); err == nil && existing != nil {
			c.Password = keepPassword(c.Password, existing.Password)
		}
	}
	if err := normalizeAndTest(r.Context(), &c); err != nil {
		web.WriteError(w, 400, "could not connect to usenet provider, check host/port/login")
		return
	}
	if err := s.Users.SaveUsenetCreds(r.Context(), user.ID, &c); err != nil {
		web.WriteError(w, 500, "failed to save credentials")
		return
	}
	s.Users.AuditLog(r.Context(), user.ID, "usenet_creds_added", c.Host, clientIP(r))
	web.WriteJSON(w, 200, map[string]any{"configured": true})
}

func (s *Server) testUsenetCreds(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	c, err := s.Users.GetUsenetCreds(r.Context(), user.ID)
	if err != nil || c == nil || c.Host == "" {
		web.WriteError(w, 400, "no saved credentials to test")
		return
	}
	if err := normalizeAndTest(r.Context(), c); err != nil {
		web.WriteError(w, 400, "could not connect to usenet provider, check host/port/login")
		return
	}
	web.WriteJSON(w, 200, map[string]any{"ok": true})
}

func keepPassword(incoming, stored string) string {
	if incoming == "" {
		return stored
	}
	return incoming
}

func normalizeAndTest(ctx context.Context, c *auth.UsenetCreds) error {
	if c.Port == 0 {
		c.Port = 119
		if c.SSL {
			c.Port = 563
		}
	}
	if c.MaxConns == 0 {
		c.MaxConns = 20
	}
	if c.MaxConns > maxUsenetConns {
		c.MaxConns = maxUsenetConns
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return download.TestCredentials(tctx, download.Credentials{
		Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password, SSL: c.SSL, MaxConns: c.MaxConns,
	})
}

func (s *Server) getUsenetCreds(w http.ResponseWriter, r *http.Request) {
	c, err := s.Users.GetUsenetCreds(r.Context(), middleware.GetUser(r).ID)
	if err != nil || c == nil {
		web.WriteJSON(w, 200, map[string]any{"configured": false})
		return
	}
	web.WriteJSON(w, 200, map[string]any{
		"configured": true,
		"host":       c.Host, "port": c.Port, "username": c.Username,
		"ssl": c.SSL, "max_conns": c.MaxConns,
	})
}

func (s *Server) delUsenetCreds(w http.ResponseWriter, r *http.Request) {
	s.Users.DeleteUsenetCreds(r.Context(), middleware.GetUser(r).ID)
	web.WriteJSON(w, 200, map[string]string{"status": "ok"})
}
