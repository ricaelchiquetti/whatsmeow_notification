package main

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow/types"
)

//go:embed web/index.html
var indexHTML []byte

const maxBody = 1 << 16

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
	mux.HandleFunc("GET /api/status", a.apiStatus)
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, _ *http.Request) {
		go a.resetSession(context.Background())
		writeJSON(w, 202, map[string]string{"ok": "resetando"})
	})
	mux.HandleFunc("GET /api/chats", a.apiChats)
	mux.HandleFunc("PUT /api/chats", a.apiSetChat)
	mux.HandleFunc("GET /api/keywords", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, a.store.Keywords()) })
	mux.HandleFunc("POST /api/keywords", a.apiAddKeyword)
	mux.HandleFunc("PATCH /api/keywords/{id}", a.apiPatchKeyword)
	mux.HandleFunc("DELETE /api/keywords/{id}", a.apiDeleteKeyword)
	mux.HandleFunc("GET /api/targets", a.apiListTargets)
	mux.HandleFunc("POST /api/targets", a.apiAddTarget)
	mux.HandleFunc("DELETE /api/targets", a.apiDeleteTarget)
	mux.HandleFunc("POST /api/targets/test", a.apiTestTarget)
	return secure(mux)
}

// secure adds headers, optional basic auth (UI_PASSWORD) and a JSON-only rule on writes (blocks cross-site form CSRF).
func secure(next http.Handler) http.Handler {
	pass := os.Getenv("UI_PASSWORD")
	user := getenv("UI_USER", "admin")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'")
		h.Set("Cache-Control", "no-store")
		if pass != "" {
			u, p, ok := r.BasicAuth()
			if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(user)) != 1 || subtle.ConstantTimeCompare([]byte(p), []byte(pass)) != 1 {
				h.Set("WWW-Authenticate", `Basic realm="wanotify"`)
				http.Error(w, "unauthorized", 401)
				return
			}
		}
		if r.Method != http.MethodGet && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "content-type must be application/json", 415)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// fail logs the real error and returns a generic message to the client.
func fail(w http.ResponseWriter, code int, msg string, err error) {
	if err != nil {
		log.Printf("[web] %s: %v", msg, err)
	}
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, 400, "json inválido", nil)
		return false
	}
	return true
}

func (a *App) apiStatus(w http.ResponseWriter, _ *http.Request) {
	a.mu.RLock()
	status, qr := a.status, a.qr
	a.mu.RUnlock()
	out := map[string]string{"status": status}
	if qr != "" {
		if png, err := qrcode.Encode(qr, qrcode.Medium, 280); err == nil {
			out["qr"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		}
	}
	writeJSON(w, 200, out)
}

func (a *App) apiChats(w http.ResponseWriter, r *http.Request) {
	cli := a.client()
	if cli == nil || !cli.IsConnected() || !cli.IsLoggedIn() {
		fail(w, 409, "whatsapp não conectado", nil)
		return
	}
	mon := a.store.MonitoredSet()
	seen := map[string]bool{}
	var out []Chat
	add := func(jid types.JID, name string) {
		s := jid.String()
		seen[s] = true
		out = append(out, Chat{JID: s, Name: name, Monitored: mon[s] != "" || hasKey(mon, s)})
	}
	groups, err := cli.GetJoinedGroups(r.Context())
	if err != nil {
		fail(w, 502, "falha ao listar grupos", err)
		return
	}
	for _, g := range groups {
		add(g.JID, g.Name)
	}
	if news, err := cli.GetSubscribedNewsletters(r.Context()); err != nil {
		log.Printf("[web] canais indisponíveis: %v", err) // optional feature; groups still returned
	} else {
		for _, n := range news {
			add(n.ID, n.ThreadMeta.Name.Text)
		}
	}
	for jid, name := range mon { // manually added IDs
		if !seen[jid] {
			out = append(out, Chat{JID: jid, Name: name, Monitored: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	writeJSON(w, 200, out)
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

func (a *App) apiSetChat(w http.ResponseWriter, r *http.Request) {
	var c Chat
	if !decode(w, r, &c) {
		return
	}
	jid, err := types.ParseJID(strings.TrimSpace(c.JID))
	if err != nil {
		fail(w, 400, "JID inválido", nil)
		return
	}
	if err := a.store.SetMonitored(jid.String(), strings.TrimSpace(c.Name), c.Monitored); err != nil {
		fail(w, 500, "erro ao salvar", err)
		return
	}
	if c.Monitored && jid.Server == types.NewsletterServer {
		go a.subscribeNewsletters()
	}
	writeJSON(w, 200, map[string]string{"ok": "salvo"})
}

func (a *App) apiAddKeyword(w http.ResponseWriter, r *http.Request) {
	var k Keyword
	if !decode(w, r, &k) {
		return
	}
	word := strings.TrimSpace(k.Word)
	if word == "" {
		fail(w, 400, "palavra vazia", nil)
		return
	}
	if k.MaxPrice < 0 {
		fail(w, 400, "preço máximo inválido", nil)
		return
	}
	if err := a.store.AddKeyword(word, k.WholeWord, k.MaxPrice); err != nil {
		fail(w, 409, "palavra já existe ou inválida", err)
		return
	}
	writeJSON(w, 201, a.store.Keywords())
}

func (a *App) apiPatchKeyword(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var k Keyword
	if err != nil || !decode(w, r, &k) {
		if err != nil {
			fail(w, 400, "id inválido", nil)
		}
		return
	}
	if k.MaxPrice < 0 {
		fail(w, 400, "preço máximo inválido", nil)
		return
	}
	if err := a.store.UpdateKeyword(id, k.Enabled, k.WholeWord, k.MaxPrice); err != nil {
		fail(w, 500, "erro ao salvar", err)
		return
	}
	writeJSON(w, 200, a.store.Keywords())
}

func (a *App) apiDeleteKeyword(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "id inválido", nil)
		return
	}
	if err := a.store.DeleteKeyword(id); err != nil {
		fail(w, 500, "erro ao salvar", err)
		return
	}
	writeJSON(w, 200, a.store.Keywords())
}

func (a *App) apiListTargets(w http.ResponseWriter, _ *http.Request) {
	targets, err := a.store.Targets()
	if err != nil {
		fail(w, 500, "erro ao ler destinatários", err)
		return
	}
	writeJSON(w, 200, targets)
}

func (a *App) apiAddTarget(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target string `json:"target"`
		Label  string `json:"label"`
	}
	if !decode(w, r, &in) {
		return
	}
	jid, err := ParseTarget(in.Target)
	if err != nil {
		fail(w, 400, err.Error(), nil)
		return
	}
	if err := a.store.AddTarget(jid.String(), strings.TrimSpace(in.Label)); err != nil {
		fail(w, 500, "erro ao salvar", err)
		return
	}
	a.apiListTargets(w, r)
}

func (a *App) apiDeleteTarget(w http.ResponseWriter, r *http.Request) {
	var in struct {
		JID string `json:"jid"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.store.DeleteTarget(in.JID); err != nil {
		fail(w, 500, "erro ao salvar", err)
		return
	}
	a.apiListTargets(w, r)
}

func (a *App) apiTestTarget(w http.ResponseWriter, _ *http.Request) {
	if err := a.sendToTarget("✅ Teste do WhatsApp Notifier: o destino está funcionando."); err != nil {
		fail(w, 502, "falha ao enviar teste: "+err.Error(), err)
		return
	}
	writeJSON(w, 200, map[string]string{"ok": "enviado"})
}
