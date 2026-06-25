// Cedar entity model + in-memory TinyTodo store for the demo server.
//
// This is the Go port of the former cedar.py. The data model (Users/Teams/Lists,
// the share-team membership trick, the Cedar JSON entity encoding) is unchanged
// from upstream cedar-policy/cedar-examples/tinytodo. The difference from the
// earlier Python fork is only WHERE authorization happens: the server now embeds
// the Cedar Go SDK and evaluates in-process (see pdp.go / main.go), instead of
// POSTing the entity store to a cedar-agent sidecar. The entity *shape* below is
// the standard Cedar JSON entities format, so it is handed straight to
// cedar.EntityMap via a json round-trip.
package main

import (
	"encoding/json"
	"strconv"
	"sync"

	cedar "github.com/cedar-policy/cedar-go"
)

// application is the single Application entity every principal/list parents to.
const application = "TinyTodo"

// userInfo mirrors the static principals from upstream entities.json. joblevel is
// a Cedar Long, location a Cedar String, both declared on entity User in the
// schema (deploy/cedar-policies/schema.cedarschema.json).
type userInfo struct {
	joblevel int
	location string
	teams    []string
}

// users — the demo principals the operator acts as on stage.
var users = map[string]userInfo{
	"kesha":  {joblevel: 5, location: "ABC17", teams: []string{"temp"}},
	"aaron":  {joblevel: 5, location: "ABC17", teams: []string{"interns"}},
	"emina":  {joblevel: 8, location: "DEF33", teams: []string{"admin"}},
	"andrew": {joblevel: 5, location: "XYZ77", teams: []string{"admin", "temp"}},
}

// teamParents — Team::"interns" is a member of Team::"temp" (interns are temps).
// The Policy 5 reveal (forbid interns CreateList) relies on this so aaron is
// denied via team membership while kesha (plain temp) is not.
var teamParents = map[string][]string{
	"temp":    {},
	"admin":   {},
	"interns": {"temp"},
}

// knownUser reports whether name is one of the static demo principals.
func knownUser(name string) bool {
	_, ok := users[name]
	return ok
}

type task struct {
	id    int
	name  string
	state string
}

type list struct {
	name       string
	owner      string
	readers    map[string]struct{}
	editors    map[string]struct{}
	tasks      []task
	nextTaskID int
}

// store is an in-memory list/task store with dynamic share membership. It is
// concurrency-safe: the Go HTTP server handles requests on many goroutines.
type store struct {
	mu         sync.RWMutex
	lists      map[string]*list
	nextListID int
}

func newStore() *store {
	return &store{lists: map[string]*list{}}
}

func (s *store) createList(owner, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := strconv.Itoa(s.nextListID)
	s.nextListID++
	s.lists[id] = &list{
		name:       name,
		owner:      owner,
		readers:    map[string]struct{}{},
		editors:    map[string]struct{}{},
		nextTaskID: 1,
	}
	return id
}

func (s *store) exists(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.lists[id]
	return ok
}

func (s *store) get(id string) (*list, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, ok := s.lists[id]
	return l, ok
}

func (s *store) listsFor(user string) []map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []map[string]any{}
	for id, l := range s.lists {
		_, isReader := l.readers[user]
		_, isEditor := l.editors[user]
		if l.owner == user || isReader || isEditor {
			out = append(out, map[string]any{"id": id, "name": l.name, "owner": l.owner})
		}
	}
	return out
}

// listView returns a JSON-safe snapshot of a list (id, name, owner, tasks) under
// the read lock, so handlers never touch the live struct while it may mutate.
func (s *store) listView(id string) (map[string]any, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, ok := s.lists[id]
	if !ok {
		return nil, false
	}
	tasks := []map[string]any{}
	for _, t := range l.tasks {
		tasks = append(tasks, map[string]any{"id": t.id, "name": t.name, "state": t.state})
	}
	return map[string]any{"id": id, "name": l.name, "owner": l.owner, "tasks": tasks}, true
}

func (s *store) deleteList(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.lists, id)
}

func (s *store) createTask(id, name string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.lists[id]
	if !ok {
		return 0, false
	}
	tid := l.nextTaskID
	l.nextTaskID++
	l.tasks = append(l.tasks, task{id: tid, name: name, state: "unchecked"})
	return tid, true
}

func (s *store) updateTask(id string, taskID int, state string) (found, listOK bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.lists[id]
	if !ok {
		return false, false
	}
	for i := range l.tasks {
		if l.tasks[i].id == taskID {
			l.tasks[i].state = state
			return true, true
		}
	}
	return false, true
}

func (s *store) deleteTask(id string, taskID int) (deleted, listOK bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.lists[id]
	if !ok {
		return false, false
	}
	before := len(l.tasks)
	kept := l.tasks[:0]
	for _, t := range l.tasks {
		if t.id != taskID {
			kept = append(kept, t)
		}
	}
	l.tasks = kept
	return len(l.tasks) != before, true
}

func (s *store) share(id, role, user string, unshare bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.lists[id]
	if !ok {
		return
	}
	bucket := l.editors
	if role == "reader" {
		bucket = l.readers
	}
	if unshare {
		delete(bucket, user)
	} else {
		bucket[user] = struct{}{}
	}
}

// entityRef encodes an entity reference inside an attribute value (Cedar JSON).
func entityRef(typ, id string) map[string]any {
	return map[string]any{"__entity": map[string]any{"type": typ, "id": id}}
}

// entityMap builds the full Cedar entity set — Application, Teams, Users, Lists
// and the per-list reader/editor Teams — and decodes it into a cedar.EntityMap.
//
// It is rebuilt per request so file-loaded policies evaluate against current
// runtime state (list ownership + live share membership). The intermediate value
// is the standard Cedar JSON entities format, identical to what the Python fork
// sent on the wire; here it is marshalled and unmarshalled straight into the SDK
// type instead of being POSTed to cedar-agent.
func (s *store) entityMap() (cedar.EntityMap, error) {
	s.mu.RLock()
	ents := []map[string]any{
		{"uid": map[string]any{"type": "Application", "id": application}, "attrs": map[string]any{}, "parents": []any{}},
	}

	for team, parents := range teamParents {
		p := []any{}
		for _, parent := range parents {
			p = append(p, map[string]any{"type": "Team", "id": parent})
		}
		ents = append(ents, map[string]any{
			"uid": map[string]any{"type": "Team", "id": team}, "attrs": map[string]any{}, "parents": p,
		})
	}

	// Per-list reader/editor teams.
	for id := range s.lists {
		ents = append(ents,
			map[string]any{"uid": map[string]any{"type": "Team", "id": id + ".readers"}, "attrs": map[string]any{}, "parents": []any{}},
			map[string]any{"uid": map[string]any{"type": "Team", "id": id + ".editors"}, "attrs": map[string]any{}, "parents": []any{}},
		)
	}

	// Users, with static team membership + dynamic per-list share membership.
	for name, u := range users {
		parents := []any{}
		for _, t := range u.teams {
			parents = append(parents, map[string]any{"type": "Team", "id": t})
		}
		parents = append(parents, map[string]any{"type": "Application", "id": application})
		for id, l := range s.lists {
			if _, ok := l.readers[name]; ok {
				parents = append(parents, map[string]any{"type": "Team", "id": id + ".readers"})
			}
			if _, ok := l.editors[name]; ok {
				parents = append(parents, map[string]any{"type": "Team", "id": id + ".editors"})
			}
		}
		ents = append(ents, map[string]any{
			"uid":     map[string]any{"type": "User", "id": name},
			"attrs":   map[string]any{"joblevel": u.joblevel, "location": u.location},
			"parents": parents,
		})
	}

	// Lists.
	for id, l := range s.lists {
		tasks := []any{}
		for _, t := range l.tasks {
			tasks = append(tasks, map[string]any{"id": t.id, "name": t.name, "state": t.state})
		}
		ents = append(ents, map[string]any{
			"uid": map[string]any{"type": "List", "id": id},
			"attrs": map[string]any{
				"name":    l.name,
				"owner":   entityRef("User", l.owner),
				"readers": entityRef("Team", id+".readers"),
				"editors": entityRef("Team", id+".editors"),
				"tasks":   tasks,
			},
			"parents": []any{map[string]any{"type": "Application", "id": application}},
		})
	}
	s.mu.RUnlock()

	raw, err := json.Marshal(ents)
	if err != nil {
		return nil, err
	}
	var em cedar.EntityMap
	if err := json.Unmarshal(raw, &em); err != nil {
		return nil, err
	}
	return em, nil
}
