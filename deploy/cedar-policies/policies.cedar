// TinyTodo base policies — the Cedar source of truth, applied as-is.
//
// The tinytodo-server embeds the Cedar Go SDK and parses THIS file directly
// (cedar.NewPolicySetFromBytes), so there is no JSON conversion step: this file
// is both what the presenter edits and what the PDP runs. It is mounted from the
// kustomize `cedar-policies` ConfigMap; commit a change → Argo CD syncs → the
// ConfigMap is updated in place → the server hot-reloads it (no pod roll, lists
// survive). That is the GitOps demo beat.
//
// The `// @id:` markers below are presenter bookmarks (cedar-go auto-numbers
// policies internally). Source: cedar-policy/cedar-examples/tinytodo.

// @id: policy0
permit (
  principal,
  action in [Action::"CreateList", Action::"GetLists"],
  resource == Application::"TinyTodo"
);

// @id: policy1
// Owners get full control of their lists. This is upstream TinyTodo verbatim,
// including the `resource is List` type guard — the Cedar Go SDK supports the
// modern `is` operator, so the workaround the old cedar-agent 0.2.2 forced
// (guarding on the `owner` attribute) is no longer needed.
//permit (principal, action, resource)
//when { resource is List && resource.owner == principal };

// @id: policy2
permit (principal, action == Action::"GetList", resource)
when { principal in resource.readers || principal in resource.editors };

// @id: policy3
permit (
  principal,
  action in [Action::"UpdateList", Action::"CreateTask", Action::"UpdateTask", Action::"DeleteTask"],
  resource
)
when { principal in resource.editors };

// ===========================================================================
// ON-STAGE BEAT — "interns may not create lists".
// Uncomment the policy body below (leave the `// @id:` marker as-is) and commit.
// Argo CD syncs, the server hot-reloads, and an intern (User::"aaron" in
// Team::"interns") is DENIED CreateList while everyone else still succeeds.
// ===========================================================================
// @id: policy5
// forbid (
//   principal in Team::"interns",
//   action == Action::"CreateList",
//   resource == Application::"TinyTodo"
// );
