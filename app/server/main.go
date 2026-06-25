// TinyTodo server (ACT 1 of the ChatLoopBackOff "Cedar on Kubernetes" livestream).
//
// A tiny todo-list service whose EVERY authorization decision is made by Cedar.
// Forked from cedar-policy/cedar-examples/tinytodo. The action/resource mapping
// mirrors upstream:
//
//	POST   /api/list/create   {uid,name}                 -> CreateList on Application
//	GET    /api/lists/get?uid=                            -> GetLists   on Application
//	GET    /api/list/get?uid=&list=                       -> GetList    on List
//	DELETE /api/list/delete   {uid,list}                  -> DeleteList on List
//	POST   /api/task/create   {uid,list,name}             -> CreateTask on List
//	POST   /api/task/update   {uid,list,task,state}       -> UpdateTask on List
//	DELETE /api/task/delete   {uid,list,task}             -> DeleteTask on List
//	POST   /api/share         {uid,list,role,share_with}   -> EditShare on List
//	DELETE /api/share         {uid,list,role,unshare_with} -> EditShare on List
//	GET    /healthz
//
// Unlike upstream (Rust, embeds the cedar crate) and the earlier Python fork
// (delegated to a cedar-agent sidecar over HTTP), this server embeds the official
// Cedar Go SDK and authorizes in-process. Policies are still GitOps-managed and
// hot-reloaded from a mounted file (see pdp.go). Authorization-denied responses
// return HTTP 200 with {"error":"Authorization Denied"} (upstream behaviour) so
// the client renders Allow/Deny without HTTP error noise.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	cedar "github.com/cedar-policy/cedar-go"
)

type server struct {
	store *store
	pdp   *pdp
}

func appResource() cedar.EntityUID {
	return cedar.NewEntityUID(cedar.EntityType("Application"), cedar.String(application))
}

func listResource(id string) cedar.EntityUID {
	return cedar.NewEntityUID(cedar.EntityType("List"), cedar.String(id))
}

// ── request helpers ────────────────────────────────────────────────────────

type request struct {
	r    *http.Request
	body map[string]any
}

func parse(r *http.Request) (*request, bool) {
	rq := &request{r: r, body: map[string]any{}}
	if r.Method == http.MethodPost || r.Method == http.MethodDelete {
		if r.ContentLength != 0 {
			if err := json.NewDecoder(r.Body).Decode(&rq.body); err != nil {
				return nil, false
			}
		}
	}
	return rq, true
}

// str reads a field from the query string first, then the JSON body.
func (q *request) str(name string) string {
	if v := q.r.URL.Query().Get(name); v != "" {
		return v
	}
	if v, ok := q.body[name].(string); ok {
		return v
	}
	return ""
}

// intField reads an integer field from query or body (JSON numbers decode to float64).
func (q *request) intField(name string) (int, bool) {
	if v := q.r.URL.Query().Get(name); v != "" {
		n, err := strconv.Atoi(v)
		return n, err == nil
	}
	switch v := q.body[name].(type) {
	case float64:
		return int(v), true
	case string:
		n, err := strconv.Atoi(v)
		return n, err == nil
	}
	return 0, false
}

// ── response helpers ───────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func badRequest(w http.ResponseWriter, msg string)  { writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg}) }
func notFound(w http.ResponseWriter)                { writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such list"}) }
func denied(w http.ResponseWriter)                  { writeJSON(w, http.StatusOK, map[string]any{"error": "Authorization Denied"}) }

// authorized validates the principal, builds the current entity set and asks the
// in-process Cedar PDP. On any failure it has already written the response and
// returns false.
func (s *server) authorized(w http.ResponseWriter, uid, action string, resource cedar.EntityUID) bool {
	if !knownUser(uid) {
		badRequest(w, "unknown principal: "+uid)
		return false
	}
	entities, err := s.store.entityMap()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "entity build failed: " + err.Error()})
		return false
	}
	if !s.pdp.authorize(uid, action, resource, entities) {
		denied(w)
		return false
	}
	return true
}

// ── handlers ───────────────────────────────────────────────────────────────

func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "policies": policyCount(s.pdp.snapshot())})
}

func (s *server) createList(w http.ResponseWriter, r *http.Request) {
	q, ok := parse(r)
	if !ok {
		badRequest(w, "invalid JSON body")
		return
	}
	uid, name := q.str("uid"), q.str("name")
	if !s.authorized(w, uid, "CreateList", appResource()) {
		return
	}
	id := s.store.createList(uid, name)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "name": name, "owner": uid})
}

func (s *server) getLists(w http.ResponseWriter, r *http.Request) {
	q, _ := parse(r)
	uid := q.str("uid")
	if !s.authorized(w, uid, "GetLists", appResource()) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": s.store.listsFor(uid)})
}

func (s *server) getList(w http.ResponseWriter, r *http.Request) {
	q, _ := parse(r)
	uid, listID := q.str("uid"), q.str("list")
	if !s.store.exists(listID) {
		notFound(w)
		return
	}
	if !s.authorized(w, uid, "GetList", listResource(listID)) {
		return
	}
	view, _ := s.store.listView(listID)
	writeJSON(w, http.StatusOK, view)
}

func (s *server) deleteList(w http.ResponseWriter, r *http.Request) {
	q, ok := parse(r)
	if !ok {
		badRequest(w, "invalid JSON body")
		return
	}
	uid, listID := q.str("uid"), q.str("list")
	if !s.store.exists(listID) {
		notFound(w)
		return
	}
	if !s.authorized(w, uid, "DeleteList", listResource(listID)) {
		return
	}
	s.store.deleteList(listID)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": listID})
}

func (s *server) createTask(w http.ResponseWriter, r *http.Request) {
	q, ok := parse(r)
	if !ok {
		badRequest(w, "invalid JSON body")
		return
	}
	uid, listID, name := q.str("uid"), q.str("list"), q.str("name")
	if !s.store.exists(listID) {
		notFound(w)
		return
	}
	if !s.authorized(w, uid, "CreateTask", listResource(listID)) {
		return
	}
	tid, _ := s.store.createTask(listID, name)
	writeJSON(w, http.StatusOK, map[string]any{"list": listID, "task": tid, "name": name})
}

func (s *server) updateTask(w http.ResponseWriter, r *http.Request) {
	q, ok := parse(r)
	if !ok {
		badRequest(w, "invalid JSON body")
		return
	}
	uid, listID := q.str("uid"), q.str("list")
	taskID, okID := q.intField("task")
	state := q.str("state")
	if !s.store.exists(listID) {
		notFound(w)
		return
	}
	if !s.authorized(w, uid, "UpdateTask", listResource(listID)) {
		return
	}
	if !okID {
		badRequest(w, "missing or invalid task id")
		return
	}
	if found, _ := s.store.updateTask(listID, taskID, state); found {
		writeJSON(w, http.StatusOK, map[string]any{"updated": true})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such task"})
}

func (s *server) deleteTask(w http.ResponseWriter, r *http.Request) {
	q, ok := parse(r)
	if !ok {
		badRequest(w, "invalid JSON body")
		return
	}
	uid, listID := q.str("uid"), q.str("list")
	taskID, okID := q.intField("task")
	if !s.store.exists(listID) {
		notFound(w)
		return
	}
	if !s.authorized(w, uid, "DeleteTask", listResource(listID)) {
		return
	}
	if !okID {
		badRequest(w, "missing or invalid task id")
		return
	}
	if deleted, _ := s.store.deleteTask(listID, taskID); deleted {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such task"})
}

func (s *server) share(w http.ResponseWriter, r *http.Request) {
	q, ok := parse(r)
	if !ok {
		badRequest(w, "invalid JSON body")
		return
	}
	uid, listID := q.str("uid"), q.str("list")
	role := q.str("role")
	if role == "" {
		role = "reader"
	}
	if role != "reader" && role != "editor" {
		badRequest(w, "role must be 'reader' or 'editor'")
		return
	}
	if !s.store.exists(listID) {
		notFound(w)
		return
	}
	if !s.authorized(w, uid, "EditShare", listResource(listID)) {
		return
	}
	unshare := r.Method == http.MethodDelete
	target := q.str("share_with")
	if unshare {
		target = q.str("unshare_with")
	}
	if !knownUser(target) {
		badRequest(w, "unknown user: "+target)
		return
	}
	s.store.share(listID, role, target, unshare)
	writeJSON(w, http.StatusOK, map[string]any{"list": listID, "role": role, "user": target, "unshared": unshare})
}

// ── wiring ─────────────────────────────────────────────────────────────────

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	policiesPath := env("CEDAR_POLICIES_PATH", "/cedar/policies.cedar")
	addr := env("TINYTODO_ADDR", "0.0.0.0") + ":" + env("TINYTODO_PORT", "8080")
	interval, err := time.ParseDuration(env("CEDAR_RELOAD_INTERVAL", "3s"))
	if err != nil {
		interval = 3 * time.Second
	}

	s := &server{store: newStore(), pdp: newPDP(policiesPath)}
	go s.pdp.watch(interval)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("POST /api/list/create", s.createList)
	mux.HandleFunc("GET /api/lists/get", s.getLists)
	mux.HandleFunc("GET /api/list/get", s.getList)
	mux.HandleFunc("DELETE /api/list/delete", s.deleteList)
	mux.HandleFunc("POST /api/task/create", s.createTask)
	mux.HandleFunc("POST /api/task/update", s.updateTask)
	mux.HandleFunc("DELETE /api/task/delete", s.deleteTask)
	mux.HandleFunc("POST /api/share", s.share)
	mux.HandleFunc("DELETE /api/share", s.share)

	log.Printf("tinytodo-server listening on %s, policies=%s (in-process Cedar PDP, reload every %s)",
		addr, policiesPath, interval)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
