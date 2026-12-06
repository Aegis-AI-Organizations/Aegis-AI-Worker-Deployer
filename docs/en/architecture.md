# Deployer Architecture: Sandbox Rendering Engine

The **Aegis AI Deployer Worker** is a **Go** Temporal worker that builds the per-scan sandbox in Kubernetes and tears it down afterwards. See [the API](./api.md) for its activities.

## Design

1. **Topology supplied by the Brain.** The Deployer renders the topology it receives in `CreateSandbox`; it does not query Neo4j itself.
2. **Dedicated namespace.** Each scan gets `aegis-war-room-<scan_id>`, not a `sandbox-*` name.
3. **Orchestration.** The Brain drives it through Temporal activities on `DEPLOYER_TASK_QUEUE`.

## Isolation as implemented

- **NetworkPolicy:** the worker creates ordinary namespaced `networking.k8s.io/v1` NetworkPolicies with default-deny egress, DNS and external-mock exceptions and the declared topology flows. It does not create Cilium cluster-wide policies.
- **Runtime:** a RuntimeClass is optional (`SANDBOX_RUNTIME_CLASS`). If it is empty or unavailable, the worker falls back to the cluster default runtime, so gVisor is not guaranteed. See [gVisor](../Infra/gvisor-sandbox.md).
- **Limits:** per-scan ResourceQuota and LimitRange objects are applied.
- **Fidelity:** rendering covers the supported topology fields (workloads, services, startup, files, resources, security contexts, readiness), not the exact security context of the real target, and not autoscaling groups, ingress or load balancers.

KEDA scaling and the least-privilege RBAC of the worker's service account are deployment configuration, not verified here.

## Flow

```mermaid
graph TD
    Brain[Brain workflow] -- "CreateSandbox(topology)" --> Deployer[Deployer worker]
    Deployer -- "render" --> K8s[Kubernetes namespace]
    K8s --> Sandbox[Sandbox workloads]
    Deployer -- "endpoints and summary" --> Brain
```
