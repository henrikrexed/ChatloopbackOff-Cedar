# Cedar PDP artifacts

The `tinytodo-server` embeds the **Cedar Go SDK** and parses these files directly
(`cedar.NewPolicySetFromBytes`), so there is **no JSON conversion step** — the
Cedar source IS the applied artifact.

| File | Role |
|------|------|
| `policies.cedar` | **Source of truth and applied artifact.** The server reads it as-is, hot-reloading on change. Edit this; it is the only file in the live-edit beat. |
| `schema.cedarschema.json` | Cedar JSON schema for TinyTodo. **Authoring/validation reference only** — Cedar evaluation does not require a schema, so the running server does not load it. Kept for documentation and CI validation. |

Source of the policies/schema: `cedar-policy/cedar-examples/tinytodo`.

## Editing policies (the GitOps loop)

1. Edit `policies.cedar`. The `// @id: <id>` markers are presenter bookmarks
   (cedar-go auto-numbers policies internally).
2. Commit `policies.cedar`.
3. Argo CD syncs → the `cedar-policies` ConfigMap is updated **in place** (its
   name is stable, no hash suffix) → the kubelet propagates the new file to the
   mounted volume → the server **hot-reloads** the policy set within a few
   seconds. The decision changes live on stage **without rolling the pod**, so
   lists created on stage survive the reveal.

## On-stage demo beat — enable "interns may not create lists" (Policy 5)

`policies.cedar` already contains Policy 5, **commented out**. During the stream,
uncomment its body (leave the `// @id: policy5` marker as-is) and commit:

```cedar
// @id: policy5
forbid (
  principal in Team::"interns",
  action == Action::"CreateList",
  resource == Application::"TinyTodo"
);
```

After sync, an intern (`User::"aaron"` in `Team::"interns"`) is **DENIED**
`CreateList` while non-interns still succeed.

## Smoke check after a sync

- `GET /healthz` on the server → `{"status":"ok","policies":<n>}` (n matches the
  active policy count).
- `kesha create-list groceries` → ALLOW (Policy 0).
- unauthorized action → DENY (a real Cedar decision, not deny-all).
