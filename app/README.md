# TinyTodo app (ACT 1) — Cedar-Go embedded fork

This is the application demoed in **ACT 1** of the ChatLoopBackOff "Cedar on
Kubernetes" livestream: a tiny todo-list service whose **every** authorization
decision is made by [Cedar](https://www.cedarpolicy.com/).

It is **forked** from
[`cedar-policy/cedar-examples/tinytodo`](https://github.com/cedar-policy/cedar-examples/tree/main/tinytodo):
the data model (Users/Teams/Lists, the actions, the schema) and the Python client
UX are preserved.

> **Server: Go, embedding the official [Cedar Go SDK](https://github.com/cedar-policy/cedar-go).**
> The server parses `deploy/cedar-policies/policies.cedar` directly and evaluates
> `cedar.Authorize(...)` **in-process**. Policy still lives outside the app, in
> Git, and is **hot-reloaded** when the file changes — so policy changes ship via
> GitOps with no rebuild **and no pod restart**.

> **Why Go (and not Python)?** Cedar has no official Python SDK. The earlier fork
> worked around that by delegating every decision to a `cedar-agent` sidecar over
> HTTP. Moving the server to Go lets it use the real Cedar SDK in-process, which
> (1) removes the sidecar, (2) lets the PDP read the `.cedar` source directly — no
> `policies.json` conversion step — and (3) supports modern Cedar syntax such as
> `resource is List`, which the pinned cedar-agent 0.2.2 rejected. The **client**
> stays Python: it is a plain HTTP CLI and never touches Cedar, so there is no SDK
> reason to port it (this mirrors upstream, whose server and client also differ).

## Layout

```
app/
  server/
    main.go     # HTTP server + handlers (net/http, method-routed mux)
    store.go    # in-memory lists/tasks + Cedar entity model (JSON entities)
    pdp.go      # embedded Cedar PDP: parse policies.cedar + hot-reload
    go.mod      # github.com/cedar-policy/cedar-go v1.8.0
  client/
    tinytodo.py # CLI the operator kubectl-execs in to act as kesha/aaron/...
```

## How a request is authorized

1. The client sends an action (e.g. `create-list`) as a principal (`--user kesha`).
2. The server maps it to a Cedar query — principal `User::"kesha"`, action
   `Action::"CreateList"`, resource `Application::"TinyTodo"` (or `List::"<id>"`).
3. The server builds the **full entity store** (static users/teams + every list
   created at runtime, in the Cedar JSON entities format), loads it into a
   `cedar.EntityMap`, and calls `cedar.Authorize(policySet, entities, request)`
   **in-process**. The policy set was parsed from `policies.cedar` at boot and is
   swapped live whenever that file changes.
4. On `Deny` the server returns `{"error":"Authorization Denied"}` and the client
   prints `DENIED`.

Because Cedar is **deny-by-default**, with an empty policy set every action is
denied — that is the tutorial's "no policy first" starting state.

## Principals (from upstream `entities.json`)

| User   | joblevel | team(s)       | notes                                   |
|--------|----------|---------------|-----------------------------------------|
| kesha  | 5        | temp          | not an intern → keeps CreateList         |
| aaron  | 5        | interns       | intern → denied CreateList by Policy 5   |
| emina  | 8        | admin         |                                          |
| andrew | 5        | admin, temp   |                                          |

`Team::"interns"` is a member of `Team::"temp"`.

## Run locally (without Kubernetes)

```bash
# 1. start the server, pointing it at the demo policy source
cd app/server
CEDAR_POLICIES_PATH=../../deploy/cedar-policies/policies.cedar \
  go run .

# 2. drive it (in another shell)
TINYTODO_SERVER_URL=http://127.0.0.1:8080 \
  python3 ../client/tinytodo.py --user kesha create-list groceries

# 3. edit deploy/cedar-policies/policies.cedar and watch the decision change
#    within a few seconds — no restart.
```

## Configuration

| Component | Env var                  | Default                       |
|-----------|--------------------------|-------------------------------|
| server    | `CEDAR_POLICIES_PATH`    | `/cedar/policies.cedar`       |
| server    | `CEDAR_RELOAD_INTERVAL`  | `3s`                          |
| server    | `TINYTODO_PORT`          | `8080`                        |
| server    | `TINYTODO_ADDR`          | `0.0.0.0`                     |
| client    | `TINYTODO_SERVER_URL`    | `http://tinytodo-server:8080` |
| client    | `TINYTODO_USER`          | (unset; or pass `--user`)     |

Images (`ghcr.io/henrikrexed/tinytodo-server:dev`, `tinytodo-client:dev`) are
built by a separate CI ticket; see the repo's GitHub Actions.
