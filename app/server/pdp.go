// In-process Cedar PDP with GitOps hot-reload.
//
// The policy set is read from a single Cedar source file (CEDAR_POLICIES_PATH,
// mounted from the cedar-policies ConfigMap). cedar-go parses the .cedar text
// DIRECTLY — there is no JSON conversion step, so deploy/cedar-policies/policies.cedar
// is both the human-edited source AND the applied artifact. When that file changes
// (a merged policy PR -> Argo sync -> ConfigMap updated in place), the watcher
// re-parses and atomically swaps the live policy set with NO pod restart, so the
// in-memory lists created on stage survive the policy reveal. That is the GitOps
// demo beat, now without a sidecar and without rolling the Deployment.
package main

import (
	"log"
	"os"
	"strings"
	"sync"
	"time"

	cedar "github.com/cedar-policy/cedar-go"
)

type pdp struct {
	path string

	mu    sync.RWMutex
	ps    *cedar.PolicySet
	mtime time.Time
}

// newPDP loads the policy set once and returns a PDP. It never fails: if the file
// is missing or unparseable at boot, the live set is an empty PolicySet, which —
// because Cedar is deny-by-default — denies everything. That is exactly the
// tutorial's "no policy first" starting state.
func newPDP(path string) *pdp {
	p := &pdp{path: path, ps: cedar.NewPolicySet()}
	p.reload()
	return p
}

// reload re-reads the policy file if its mtime advanced and swaps the live set.
// A parse error keeps the previous good set (and is logged) so a fat-fingered
// commit can't blank out authorization mid-demo.
func (p *pdp) reload() {
	info, err := os.Stat(p.path)
	if err != nil {
		log.Printf("tinytodo-server: policy file stat failed (keeping current set): %v", err)
		return
	}
	p.mu.RLock()
	unchanged := !info.ModTime().After(p.mtime)
	p.mu.RUnlock()
	if unchanged {
		return
	}

	data, err := os.ReadFile(p.path)
	if err != nil {
		log.Printf("tinytodo-server: policy file read failed (keeping current set): %v", err)
		return
	}

	// "No policy first" beat (TUTORIAL A1.1): the presenter empties the file by
	// commenting everything out. Treat a comment-only/empty file as an explicit
	// empty set (deny-all) rather than relying on parser behaviour for that case.
	var ps *cedar.PolicySet
	if looksEmpty(data) {
		ps = cedar.NewPolicySet()
	} else if ps, err = cedar.NewPolicySetFromBytes(p.path, data); err != nil {
		log.Printf("tinytodo-server: policy parse FAILED (keeping current set): %v", err)
		return
	}

	p.mu.Lock()
	p.ps = ps
	p.mtime = info.ModTime()
	p.mu.Unlock()
	log.Printf("tinytodo-server: loaded %d policies from %s (mtime %s)",
		policyCount(ps), p.path, info.ModTime().UTC().Format(time.RFC3339))
}

// watch polls the policy file and reloads on change. ConfigMap volume updates
// land as an in-place file rewrite (stable ConfigMap name, see deploy/kustomization.yaml),
// which the kubelet propagates within ~30-90s; a short poll picks it up quickly.
func (p *pdp) watch(interval time.Duration) {
	for range time.Tick(interval) {
		p.reload()
	}
}

// snapshot returns the live policy set (for read-only inspection, e.g. /healthz).
func (p *pdp) snapshot() *cedar.PolicySet {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.ps
}

// authorize evaluates the current policy set. A missing/parse-failed set is empty
// -> deny. principal/action are always User/Action; resource type varies.
func (p *pdp) authorize(principal, action string, resource cedar.EntityUID, entities cedar.EntityMap) bool {
	p.mu.RLock()
	ps := p.ps
	p.mu.RUnlock()

	req := cedar.Request{
		Principal: cedar.NewEntityUID(cedar.EntityType("User"), cedar.String(principal)),
		Action:    cedar.NewEntityUID(cedar.EntityType("Action"), cedar.String(action)),
		Resource:  resource,
	}
	decision, _ := cedar.Authorize(ps, entities, req)
	return decision == cedar.Allow
}

// looksEmpty reports whether the Cedar source carries no policy text — only
// // line comments, /* */ block comments and whitespace. Used to make the
// "empty policy set" demo state deterministic.
func looksEmpty(data []byte) bool {
	s := string(data)
	// Strip /* ... */ block comments (non-nested, good enough for the demo file).
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			break
		}
		j := strings.Index(s[i:], "*/")
		if j < 0 {
			s = s[:i]
			break
		}
		s = s[:i] + s[i+j+2:]
	}
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		return false
	}
	return true
}

// policyCount counts policies in a set for the boot/reload log line.
func policyCount(ps *cedar.PolicySet) int {
	n := 0
	for range ps.All() {
		n++
	}
	return n
}
